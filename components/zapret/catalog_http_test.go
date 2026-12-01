//go:build !minimal

package zapret

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-component-zapret/strategy"
	"github.com/MalenkiySolovey/solovey-ui/componenthost"
	"github.com/MalenkiySolovey/solovey-ui/componenthost/supervisor"
	dbsqlite "github.com/MalenkiySolovey/solovey-ui/database/sqlite"
	"github.com/MalenkiySolovey/solovey-ui/internal/zapretactivation"
	"github.com/MalenkiySolovey/solovey-ui/internal/zapretactivation/catalogstore"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func TestDraftAndPresetRoutesRequireAdminBeforeReadingInput(t *testing.T) {
	for _, tc := range []struct {
		method, path, scope string
	}{
		{http.MethodPost, "/strategies/import/preview", "zapret.strategies.preview"},
		{http.MethodPost, "/strategies/import", "zapret.strategies.write"},
		{http.MethodGet, "/strategies/lua-drafts", "zapret.strategies.read"},
		{http.MethodPost, "/strategies/lua-drafts", "zapret.strategies.write"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			allow := false
			server := gin.New()
			registerRoutes(server.Group("/api"), componenthost.Ports{
				Auth: componenthost.AuthDeps{RequireScope: func(c *gin.Context, scope string, roles ...string) bool {
					if scope != tc.scope || len(roles) != 1 || roles[0] != "admin" {
						t.Fatalf("unexpected authority: %q %v", scope, roles)
					}
					if !allow {
						c.AbortWithStatus(http.StatusForbidden)
					}
					return allow
				}},
				HTTP: componenthost.HTTPDeps{JSONObj: func(c *gin.Context, _ any, err error) {
					if err == nil {
						t.Fatal("invalid input passed request validation")
					}
					c.JSON(http.StatusBadRequest, gin.H{"msg": err.Error()})
				}},
			})
			request := func(body string) *httptest.ResponseRecorder {
				res := httptest.NewRecorder()
				server.ServeHTTP(res, httptest.NewRequest(tc.method, "/api/components/zapret"+tc.path, strings.NewReader(body)))
				return res
			}
			if res := request("invalid"); res.Code != http.StatusForbidden {
				t.Fatalf("unauthorized request received %d: %s", res.Code, res.Body)
			}
			if tc.method == http.MethodGet {
				return // The authorized snapshot is covered by the Backend browser fixture.
			}
			allow = true
			inputs := [][2]string{
				{`{"preset":{"format":"native","content":"AA==","path":"local"}}`, "invalid Zapret request"},
				{`{"preset":{"format":"native","format":"zip","content":"AA=="}}`, "invalid Zapret request"},
				{`{"preset":{"format":"native","content":"AA=="}}`, "missing Zapret catalog revision"},
				{strings.Repeat(" ", maxPresetEnvelope+1), "transfer limit"},
			}
			if tc.path == "/strategies/lua-drafts" {
				inputs = [][2]string{
					{`{"action":"create","draft":{"origin":"external","path":"local"}}`, "invalid Zapret request"},
					{`{"action":"create","draft":{"origin":"administrator"}}`, "missing Lua draft source"},
					{`{"action":"create","draft":{"origin":"administrator","source":""}}`, "missing Zapret catalog revision"},
					{`{"action":"execute"}`, "unknown Lua draft change"},
					{strings.Repeat(" ", 512<<10), "transfer limit"},
				}
			}
			for _, input := range inputs {
				if res := request(input[0]); res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), input[1]) {
					t.Errorf("expected %q, got %d: %s", input[1], res.Code, res.Body)
				}
			}
		})
	}
}

func TestZapretInactiveLuaStorageProjectionAndExportAuthority(t *testing.T) {
	openZapretArchiveDB(t)
	if err := supervisor.New(componenthost.Deps{}).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	initial, err := catalogstore.Read(dbsqlite.DB())
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := readCatalog(initial)
	if err != nil {
		t.Fatal(err)
	}
	const id = "ui-zapret-inactive-lua"
	const luaID = "observe"
	source := strategy.LuaDraft{Origin: "administrator", Source: "function observe() return VERDICT_PASS end\n"}
	catalog, err = catalog.WithLuaDraft(luaID, &source)
	if err != nil {
		t.Fatal(err)
	}
	const raw = "--filter-tcp=18080 --lua-desync=pass\n--new --skip --filter-tcp=18081 --lua-desync=observe"
	catalog.Records[id], err = catalog.SealDraft(strategy.Draft{ID: id, Name: "Paused Lua", Raw: new(raw),
		ManagedLua: []strategy.LuaReference{{ID: luaID, Revision: source.Revision()}}})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	if err := dbsqlite.DB().Transaction(func(tx *gorm.DB) error { return catalogstore.Save(tx, initial, data) }); err != nil {
		t.Fatal(err)
	}
	restoredJSON, err := catalogstore.Read(dbsqlite.DB())
	if err != nil {
		t.Fatal(err)
	}
	restored, err := readCatalog(restoredJSON)
	if err != nil || restored.Revision() != catalog.Revision() {
		t.Fatalf("inactive Lua catalog changed on store round trip: %v", err)
	}
	projected := zapretactivation.Validation{Bindings: []zapretactivation.Request{{OutboundRef: "one", StrategyRef: id}}}
	if err := catalogstore.LoadSelected(dbsqlite.DB(), &projected); err != nil {
		t.Fatal(err)
	}
	if len(projected.Definitions[id]) == 0 || len(projected.LuaSources) != 0 {
		t.Fatal("inactive source entered the runtime projection or the active definition was lost")
	}
	admin := false
	ports := componenthost.Ports{
		Auth: componenthost.AuthDeps{RequireScope: func(c *gin.Context, scope string, roles ...string) bool {
			if scope != "zapret.strategies.read" || len(roles) != 1 || roles[0] != "admin" {
				t.Fatalf("unexpected authority: %q %v", scope, roles)
			}
			if !admin {
				c.AbortWithStatus(http.StatusForbidden)
			}
			return admin
		}},
		HTTP: componenthost.HTTPDeps{JSONObj: func(c *gin.Context, data any, err error) {
			if err != nil {
				c.String(http.StatusBadRequest, "%s", err)
				return
			}
			c.JSON(http.StatusOK, data)
		}},
	}
	server := gin.New()
	server.GET("/strategies/:id/export", func(c *gin.Context) { exportPreset(c, ports, restored) })
	get := func(format string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/strategies/"+id+"/export?format="+format, nil))
		return response
	}
	for _, format := range []string{"json", "zip"} {
		if res := get(format); res.Code != http.StatusForbidden {
			t.Fatalf("read-only %s export returned HTTP %d", format, res.Code)
		}
	}
	admin = true
	response := get("json")
	var transfer strategy.Transfer
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" ||
		json.Unmarshal(response.Body.Bytes(), &transfer) != nil || transfer.LuaSources[luaID+"/"+source.Revision()] != source {
		t.Fatal("administrator did not receive the inactive source in a private transfer")
	}
	if res := get("native"); res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "managed dependencies") {
		t.Fatalf("native export would drop the inactive dependency: %d %s", res.Code, res.Body)
	}
}

func presetCatalogRequests(t *testing.T) func(context.Context, string, []byte) *httptest.ResponseRecorder {
	t.Helper()
	openZapretArchiveDB(t)
	if err := supervisor.New(componenthost.Deps{}).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	server := gin.New()
	registerRoutes(server.Group("/api"), componenthost.Ports{
		Auth:    componenthost.AuthDeps{RequireScope: func(*gin.Context, string, ...string) bool { return true }},
		Request: componenthost.RequestDeps{Actor: func(*gin.Context) string { return "test-admin" }},
		HTTP: componenthost.HTTPDeps{JSONObj: func(c *gin.Context, payload any, err error) {
			if err != nil {
				c.String(http.StatusBadRequest, "%s", err)
				return
			}
			c.JSON(http.StatusOK, payload)
		}},
	})
	return func(ctx context.Context, suffix string, payload []byte) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/components/zapret/strategies"+suffix, bytes.NewReader(payload))
		server.ServeHTTP(response, request)
		return response
	}
}

func TestJSONPresetRespectsExpansionWorkspace(t *testing.T) {
	post := presetCatalogRequests(t)
	initial, err := catalogstore.Read(dbsqlite.DB())
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := readCatalog(initial)
	if err != nil {
		t.Fatal(err)
	}
	record, err := (strategy.Catalog{}).SealDraft(strategy.Draft{ID: "transfer", Name: "JSON transfer", Raw: new("# Operator note\n--filter-tcp=18080\n")})
	if err != nil {
		t.Fatal(err)
	}
	source := strategy.Catalog{Schema: strategy.CatalogSchema, Records: map[string]strategy.Record{"transfer": record}}
	transfer, err := source.Export("transfer")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(transfer)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{
		"expectedRevision": catalog.Revision(),
		"preset":           strategy.PresetInput{Format: "json", Content: data},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	want := fmt.Sprintf("preset JSON needs %d bytes; import workspace provides 0 bytes", len(data))
	for _, suffix := range []string{"/import/preview", "/import"} {
		response := post(ctx, suffix, body)
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), want) {
			t.Fatalf("%s without workspace: got %d %q, want refusal %q", suffix, response.Code, response.Body, want)
		}
	}
	unchanged, err := catalogstore.Read(dbsqlite.DB())
	if err != nil || !bytes.Equal(unchanged, initial) {
		t.Fatalf("refusal modified the catalog: %v", err)
	}

	preview := post(t.Context(), "/import/preview", body)
	var review strategy.PresetPreview
	if preview.Code != http.StatusOK || json.Unmarshal(preview.Body.Bytes(), &review) != nil || review.Record == nil || review.Source != record.Raw {
		t.Fatalf("JSON preview with workspace returned %d: %s", preview.Code, preview.Body)
	}
	saved := post(t.Context(), "/import", body)
	var view catalogView
	if saved.Code != http.StatusOK || json.Unmarshal(saved.Body.Bytes(), &view) != nil || len(view.Catalog.Records) != len(catalog.Records)+1 {
		t.Fatalf("JSON import with workspace returned %d: %s", saved.Code, saved.Body)
	}
	for id, item := range view.Catalog.Records {
		if _, exists := catalog.Records[id]; !exists && (item.Raw != record.Raw || item.Name != record.Name) {
			t.Fatal("saved JSON import lost its source or name")
		}
	}
}

func TestComposedNativePresetUsesEditingWorkspace(t *testing.T) {
	post := presetCatalogRequests(t)
	initial, err := catalogstore.Read(dbsqlite.DB())
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := readCatalog(initial)
	if err != nil {
		t.Fatal(err)
	}
	native := strings.Repeat("# Примечание автора к списку целей\n", 10400) + `--template=scope --filter-tcp=18080 --filter-l3=ipv4
--new --template=header --payload=http_req --out-range=-d1 --lua-desync=http_hostcase:spell=hOsT
--new --template=domain --payload=http_req --out-range=d2- --lua-desync=http_domcase
--new --template=web --import=scope --filter-l7=http --import=header --import=domain
--new=active --import=web
`
	body, err := json.Marshal(map[string]any{
		"expectedRevision": catalog.Revision(),
		"preset":           strategy.PresetInput{Format: "native", Name: "Composed template", Content: []byte(native)},
	})
	if err != nil {
		t.Fatal(err)
	}
	decodePreview := func(ctx context.Context) strategy.PresetPreview {
		t.Helper()
		response := post(ctx, "/import/preview", body)
		var preview strategy.PresetPreview
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &preview) != nil {
			t.Fatalf("preview returned %d: %s", response.Code, response.Body)
		}
		return preview
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if preview := decodePreview(ctx); preview.Record != nil || len(preview.Issues) != 1 ||
		!strings.Contains(preview.Issues[0].Message, "preset expansion workspace") {
		t.Fatalf("preview with no workspace was not refused: %+v", preview)
	}
	preview := decodePreview(t.Context())
	if preview.Record == nil || preview.Record.Raw != native || len(preview.Record.Definition.Profiles) != 1 {
		t.Fatalf("native preview lost its source or profile: %+v", preview)
	}
	actions := preview.Record.Definition.Profiles[0].HTTPActions
	want := []strategy.HTTPAction{
		{Name: strategy.HTTPHostCase, Spell: "hOsT", OutRange: "-d1"},
		{Name: strategy.HTTPDomainCase, OutRange: "d2-"},
	}
	if !slices.Equal(actions, want) {
		t.Fatalf("native preview lost the action order or its ranges: %+v", actions)
	}
	response := post(t.Context(), "/import", body)
	var view catalogView
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil || len(view.Catalog.Records) != 1 {
		t.Fatalf("native import returned %d: %s", response.Code, response.Body)
	}
	for id, record := range view.Catalog.Records {
		if record.Raw != native || len(record.Definition.Profiles) != 1 ||
			!slices.Equal(record.Definition.Profiles[0].HTTPActions, want) {
			t.Fatal("saved strategy differs from the import preview")
		}
		updated := strings.Replace(native, "spell=hOsT", "spell=HoSt", 1)
		draft := strategy.Draft{Name: record.Name, Raw: &updated}
		previewBody, err := json.Marshal(struct {
			strategy.Draft
			ExpectedRevision string `json:"expectedRevision"`
		}{draft, view.Revision})
		if err != nil {
			t.Fatal(err)
		}
		editBody, err := json.Marshal(catalogChange{Action: "edit", ID: id, ExpectedRevision: view.Revision, Draft: &draft})
		if err != nil {
			t.Fatal(err)
		}
		if len(previewBody) <= maxEditorEnvelope || len(editBody) <= maxEditorEnvelope {
			t.Fatal("fixture must exceed the ordinary editor envelope")
		}
		preview := post(t.Context(), "/preview", previewBody)
		var reviewed strategy.Record
		editedActions := slices.Clone(want)
		editedActions[0].Spell = "HoSt"
		if preview.Code != http.StatusOK || json.Unmarshal(preview.Body.Bytes(), &reviewed) != nil ||
			reviewed.Raw != updated || len(reviewed.Definition.Profiles) != 1 ||
			!slices.Equal(reviewed.Definition.Profiles[0].HTTPActions, editedActions) {
			t.Fatalf("large native edit preview did not retain the draft: status=%d", preview.Code)
		}
		if refused := post(ctx, "", editBody); refused.Code != http.StatusBadRequest ||
			!strings.Contains(refused.Body.String(), "transfer limit") {
			t.Fatalf("large edit without workspace was not refused: status=%d", refused.Code)
		}
		// The unchanged revision must still admit the same edit after refusal.
		var edited catalogView
		response := post(t.Context(), "", editBody)
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &edited) != nil {
			t.Fatalf("large native edit was not saved: status=%d", response.Code)
		}
		if saved := edited.Catalog.Records[id]; saved.Raw != updated || len(saved.Definition.Profiles) != 1 ||
			!slices.Equal(saved.Definition.Profiles[0].HTTPActions, editedActions) {
			t.Fatal("saved native edit differs from its preview")
		}
	}
}
