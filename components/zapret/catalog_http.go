//go:build !minimal

package zapret

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"

	"github.com/MalenkiySolovey/solovey-component-zapret/strategy"
	"github.com/MalenkiySolovey/solovey-ui/componenthost"
	broker "github.com/MalenkiySolovey/solovey-ui/internal/ops/privilegedbroker"
	"github.com/MalenkiySolovey/solovey-ui/service"
	pressureservice "github.com/MalenkiySolovey/solovey-ui/service/resourcepressure"
	"github.com/gin-gonic/gin"
)

func registerRoutes(routes *gin.RouterGroup, ports componenthost.Ports) {
	group := routes.Group("/components/zapret")
	group.GET("/strategies", func(c *gin.Context) {
		if !ports.Auth.RequireScope(c, "zapret.strategies.read", "read", "admin") {
			return
		}
		writeCatalog(c, ports, service.NewConfigServiceWithRuntime(nil))
	})
	group.POST("/strategies", func(c *gin.Context) {
		if !ports.Auth.RequireScope(c, "zapret.strategies.write", "admin") {
			return
		}
		var change catalogChange
		release, err := admitEditorRequest(c, &change)
		if err != nil {
			ports.HTTP.JSONObj(c, nil, err)
			return
		}
		defer release()
		if err := change.prepare(); err != nil {
			ports.HTTP.JSONObj(c, nil, err)
			return
		}
		config := service.NewConfigServiceWithRuntime(nil)
		err = config.SaveZapretCatalog(change.Action, change.ID, change.ExpectedRevision, ports.Request.Actor(c), change.mutate)
		if err != nil {
			ports.HTTP.JSONObj(c, nil, err)
			return
		}
		writeCatalog(c, ports, config)
	})
	group.POST("/strategies/preview", func(c *gin.Context) {
		if !ports.Auth.RequireScope(c, "zapret.strategies.preview", "admin") {
			return
		}
		var request struct {
			strategy.Draft
			ExpectedRevision string `json:"expectedRevision,omitempty"`
		}
		release, err := admitEditorRequest(c, &request)
		if err != nil {
			ports.HTTP.JSONObj(c, nil, err)
			return
		}
		defer release()
		request.Draft.ID = "ui-zapret-preview"
		var catalog strategy.Catalog
		if request.ExpectedRevision != "" || len(request.ListRefs) > 0 {
			var err error
			catalog, err = readCatalogAtRevision(request.ExpectedRevision)
			if err != nil {
				ports.HTTP.JSONObj(c, nil, err)
				return
			}
		}
		value, err := catalog.SealDraft(request.Draft)
		ports.HTTP.JSONObj(c, struct {
			strategy.Record
			VisualEditable bool `json:"visualEditable"`
		}{value, err == nil && value.VisualEditable()}, err)
	})
	group.POST("/strategies/import/preview", func(c *gin.Context) { handlePreset(c, ports, true) })
	group.POST("/strategies/import", func(c *gin.Context) { handlePreset(c, ports, false) })
	group.GET("/strategies/lua-drafts", func(c *gin.Context) {
		if !ports.Auth.RequireScope(c, "zapret.strategies.read", "admin") {
			return
		}
		writeLuaDrafts(c, ports)
	})
	group.POST("/strategies/lua-drafts", func(c *gin.Context) { handleLuaDraft(c, ports) })
	group.GET("/strategies/:id/export", func(c *gin.Context) {
		if !ports.Auth.RequireScope(c, "zapret.strategies.read", "read", "admin") {
			return
		}
		catalog, err := readCatalogAtRevision(c.Query("expectedRevision"))
		if err != nil {
			ports.HTTP.JSONObj(c, nil, err)
			return
		}
		exportPreset(c, ports, catalog)
	})
	group.POST("/diagnose", func(c *gin.Context) {
		if !ports.Auth.RequireScope(c, "zapret.diagnose", "admin") {
			return
		}
		if ports.Rate.CheckRateLimit == nil || ports.Request.RemoteIP == nil {
			ports.HTTP.JSONObj(c, nil, errors.New("diagnostic rate limiter is unavailable"))
			return
		}
		if _, err := ports.Rate.CheckRateLimit("zapret:" + ports.Request.RemoteIP(c)); err != nil {
			ports.HTTP.JSONObj(c, nil, err)
			return
		}
		var request diagnosticRequest
		if err := readRequest(c, &request); err != nil {
			ports.HTTP.JSONObj(c, nil, err)
			return
		}
		result, err := service.NewConfigServiceWithRuntime(nil).DiagnoseZapret(c.Request.Context(), request.OutboundRef, request.authorize)
		ports.HTTP.JSONObj(c, result, err)
	})
}

const maxEditorEnvelope = ((strategy.MaxPresetBytes+2)/3)*4 + (256 << 10)

// In addition to the base64 payload, budget for the archive's explicitly
// selected dependency IDs. The 256 KiB metadata allowance covers 128 ZIP
// path/ID pairs (261-byte paths, 64-byte IDs), JSON escaping and fields.
// The strategy owner still validates decoded content and all dependencies.
const maxPresetEnvelope = ((strategy.MaxPresetTransferBytes+2)/3)*4 + (256 << 10)
const maxLuaDraftEnvelope = ((strategy.MaxLuaSourceBytes+2)/3)*4 + 2048

// Serialize catalog operations that use the transient workspace for large inputs.
var catalogWorkspace sync.Mutex

func presetWorkspace(ctx context.Context) int {
	return pressureservice.Shared().MemoryWorkspace(ctx, strategy.DefaultPresetExpandedBytes, strategy.MaxPresetExpandedBytes)
}

// Large editor submissions share the Host workspace already used by preset
// operations. Keep the ordinary request allowance available under pressure.
func admitEditorRequest(c *gin.Context, target any) (func(), error) {
	limit := int64(maxEditorEnvelope)
	if length := c.Request.ContentLength; length >= 0 && length <= limit {
		return func() {}, readRequestLimit(c, target, limit)
	}
	if !catalogWorkspace.TryLock() {
		return nil, errors.New("another Zapret catalog operation is using the workspace; retry after it finishes")
	}
	limit = max(limit, int64(presetWorkspace(c.Request.Context())))
	if err := readRequestLimit(c, target, limit); err != nil {
		catalogWorkspace.Unlock()
		return nil, err
	}
	return catalogWorkspace.Unlock, nil
}

func writeLuaDrafts(c *gin.Context, ports componenthost.Ports) {
	c.Header("Cache-Control", "no-store")
	snapshot, err := service.NewConfigServiceWithRuntime(nil).ZapretCatalog()
	if err != nil {
		ports.HTTP.JSONObj(c, nil, err)
		return
	}
	catalog, err := readCatalog(snapshot.Catalog)
	if err != nil {
		ports.HTTP.JSONObj(c, nil, err)
		return
	}
	ports.HTTP.JSONObj(c, struct {
		Revision        string                       `json:"revision"`
		Drafts          map[string]strategy.LuaDraft `json:"drafts"`
		DraftRevisions  map[string]string            `json:"draftRevisions"`
		RevisionSources map[string]strategy.LuaDraft `json:"revisionSources,omitempty"`
	}{catalog.Revision(), catalog.LuaDrafts, luaDraftRevisions(catalog.LuaDrafts), catalog.LuaRevisions}, nil)
}

func luaDraftRevisions(drafts map[string]strategy.LuaDraft) map[string]string {
	revisions := make(map[string]string, len(drafts))
	for id, draft := range drafts {
		if draft.Source != "" {
			revisions[id] = draft.Revision()
		}
	}
	return revisions
}

func handleLuaDraft(c *gin.Context, ports componenthost.Ports) {
	if !ports.Auth.RequireScope(c, "zapret.strategies.write", "admin") {
		return
	}
	var request struct {
		Action           string `json:"action"`
		ID               string `json:"id"`
		ExpectedRevision string `json:"expectedRevision"`
		Draft            *struct {
			Origin    string  `json:"origin"`
			SourceRef string  `json:"sourceRef,omitempty"`
			Source    *[]byte `json:"source"`
		} `json:"draft,omitempty"`
	}
	if err := readRequestLimit(c, &request, maxLuaDraftEnvelope); err != nil {
		ports.HTTP.JSONObj(c, nil, err)
		return
	}
	switch request.Action {
	case "create", "edit", "import", "delete":
	default:
		ports.HTTP.JSONObj(c, nil, errors.New("unknown Lua draft change"))
		return
	}
	change := catalogChange{Action: request.Action + "-lua-draft", ID: request.ID, ExpectedRevision: request.ExpectedRevision}
	if draft := request.Draft; draft != nil {
		if draft.Source == nil {
			ports.HTTP.JSONObj(c, nil, errors.New("missing Lua draft source"))
			return
		}
		change.luaDraft = &strategy.LuaDraft{
			Origin: draft.Origin, SourceRef: draft.SourceRef, Source: string(*draft.Source), Imported: request.Action == "import",
		}
	}
	if err := change.prepare(); err != nil {
		ports.HTTP.JSONObj(c, nil, err)
		return
	}
	config := service.NewConfigServiceWithRuntime(nil)
	if err := config.SaveZapretCatalog(change.Action, change.ID, change.ExpectedRevision, ports.Request.Actor(c), change.mutate); err != nil {
		ports.HTTP.JSONObj(c, nil, err)
		return
	}
	writeLuaDrafts(c, ports)
}

func handlePreset(c *gin.Context, ports componenthost.Ports, preview bool) {
	scope := "zapret.strategies.write"
	if preview {
		scope = "zapret.strategies.preview"
	}
	if !ports.Auth.RequireScope(c, scope, "admin") {
		return
	}
	var request struct {
		ExpectedRevision string               `json:"expectedRevision"`
		Preset           strategy.PresetInput `json:"preset"`
	}
	if err := readRequestLimit(c, &request, maxPresetEnvelope); err != nil {
		ports.HTTP.JSONObj(c, nil, err)
		return
	}
	change := catalogChange{Action: "import-preset", ExpectedRevision: request.ExpectedRevision, preset: &request.Preset}
	if err := change.prepare(); err != nil {
		ports.HTTP.JSONObj(c, nil, err)
		return
	}
	switch request.Preset.Format {
	case "native", "json", "zip":
		if !catalogWorkspace.TryLock() {
			ports.HTTP.JSONObj(c, nil, errors.New("another Zapret preset operation is using the expansion workspace; retry after it finishes"))
			return
		}
		defer catalogWorkspace.Unlock()
		change.presetWorkspace = presetWorkspace(c.Request.Context())
	}
	if preview {
		catalog, err := readCatalogAtRevision(change.ExpectedRevision)
		if err != nil {
			ports.HTTP.JSONObj(c, nil, err)
			return
		}
		_, review, err := catalog.PreparePresetWithin(change.ID, request.Preset, change.presetWorkspace)
		ports.HTTP.JSONObj(c, review, err)
		return
	}
	config := service.NewConfigServiceWithRuntime(nil)
	if err := config.SaveZapretCatalog(change.Action, change.ID, change.ExpectedRevision, ports.Request.Actor(c), change.mutate); err != nil {
		ports.HTTP.JSONObj(c, nil, err)
		return
	}
	writeCatalog(c, ports, config)
}

func exportPreset(c *gin.Context, ports componenthost.Ports, catalog strategy.Catalog) {
	id := c.Param("id")
	record, exists := catalog.Records[id]
	if len(record.LuaSelections()) != 0 {
		if !ports.Auth.RequireScope(c, "zapret.strategies.read", "admin") {
			return
		}
		c.Header("Cache-Control", "no-store")
	}
	switch c.Query("format") {
	case "", "json":
		transfer, err := catalog.Export(id)
		ports.HTTP.JSONObj(c, transfer, err)
	case "zip":
		if !catalogWorkspace.TryLock() {
			ports.HTTP.JSONObj(c, nil, errors.New("another Zapret preset operation is using the expansion workspace; retry after it finishes"))
			return
		}
		defer catalogWorkspace.Unlock()
		data, err := catalog.ExportPackageWithin(id, presetWorkspace(c.Request.Context()))
		if err != nil {
			ports.HTTP.JSONObj(c, nil, err)
			return
		}
		c.Header("Content-Disposition", `attachment; filename="strategy.zip"`)
		c.Data(http.StatusOK, "application/zip", data)
	case "native":
		if !exists {
			ports.HTTP.JSONObj(c, nil, errors.New("native strategy does not exist"))
			return
		}
		if len(record.ListRefs) != 0 || len(record.Definition.BlobData) != 0 || len(record.LuaSelections()) != 0 {
			ports.HTTP.JSONObj(c, nil, errors.New("export ZIP or JSON to keep this Strategy's managed dependencies"))
			return
		}
		c.Header("Content-Disposition", `attachment; filename="strategy.txt"`)
		c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(record.Raw))
	default:
		ports.HTTP.JSONObj(c, nil, errors.New("unknown Zapret export format"))
	}
}

func readCatalogAtRevision(revision string) (strategy.Catalog, error) {
	if len(revision) != 64 {
		return strategy.Catalog{}, errors.New("missing Zapret catalog revision")
	}
	snapshot, err := service.NewConfigServiceWithRuntime(nil).ZapretCatalog()
	if err != nil {
		return strategy.Catalog{}, err
	}
	catalog, err := readCatalog(snapshot.Catalog)
	if err == nil && catalog.Revision() != revision {
		err = errors.New("the Zapret strategy catalog changed; reload before continuing")
	}
	return catalog, err
}

func writeCatalog(c *gin.Context, ports componenthost.Ports, config *service.ConfigService) {
	snapshot, err := config.ZapretCatalog()
	if err != nil {
		ports.HTTP.JSONObj(c, nil, err)
		return
	}
	view, err := makeCatalogView(snapshot)
	if err == nil && ports.Request.Actor != nil {
		if actor := ports.Request.Actor(c); actor != "" {
			view.PreferenceKey = fmt.Sprintf("%x", sha256.Sum256([]byte("zapret-ui/preferences/v1:"+actor)))
		}
	}
	ports.HTTP.JSONObj(c, view, err)
}

func readRequest(c *gin.Context, target any) error {
	return readRequestLimit(c, target, 32<<10)
}

func readRequestLimit(c *gin.Context, target any, limit int64) error {
	data, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
	var size *http.MaxBytesError
	if errors.As(err, &size) {
		return fmt.Errorf("the Zapret request exceeds its %d-byte transfer limit", limit)
	}
	if err != nil || broker.DecodeBoundedJSON(data, target, limit) != nil {
		return errors.New("invalid Zapret request")
	}
	return nil
}
