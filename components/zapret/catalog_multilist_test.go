//go:build !minimal

package zapret

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-component-zapret/strategy"
	"github.com/MalenkiySolovey/solovey-ui/componenthost"
	"github.com/MalenkiySolovey/solovey-ui/componenthost/supervisor"
	dbbackup "github.com/MalenkiySolovey/solovey-ui/database/backup"
	dbsqlite "github.com/MalenkiySolovey/solovey-ui/database/sqlite"
	"github.com/MalenkiySolovey/solovey-ui/internal/zapretactivation"
	"github.com/MalenkiySolovey/solovey-ui/internal/zapretactivation/catalogstore"
	"github.com/gin-gonic/gin"
)

func TestRepeatedNativeFilterReferencesThroughCatalogRestore(t *testing.T) {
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
	request := func(method, suffix string, body any, status int, result any) string {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), method, "/api/components/zapret/strategies"+suffix, bytes.NewReader(data)))
		if response.Code != status {
			t.Fatalf("%s %s returned %d: %s", method, suffix, response.Code, response.Body)
		}
		if result != nil && json.Unmarshal(response.Body.Bytes(), result) != nil {
			t.Fatalf("%s %s did not return the expected JSON: %s", method, suffix, response.Body)
		}
		return response.Body.String()
	}
	backup := func() []byte {
		t.Helper()
		data, err := dbbackup.Export("")
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	dbbackup.SetSendSighupHook(func() error { return nil })
	t.Cleanup(func() { dbbackup.SetSendSighupHook(nil) })
	restore := func(data []byte) {
		t.Helper()
		if err := dbbackup.Restore(zapretArchive{bytes.NewReader(data)}); err != nil {
			t.Fatal(err)
		}
	}

	var view catalogView
	request(http.MethodGet, "", nil, http.StatusOK, &view)
	request(http.MethodPost, "", catalogChange{Action: "create-list", ID: "original", ExpectedRevision: view.Revision,
		List: &strategy.NamedList{Kind: strategy.HostListKind, Entries: []string{"original.example"}}}, http.StatusOK, &view)
	legacyJSON := request(http.MethodPost, "", catalogChange{Action: "create", ExpectedRevision: view.Revision,
		Draft: &strategy.Draft{Name: "Original", Profiles: []strategy.Profile{{ID: "original", Protocol: "tcp", Ports: []uint16{8443}}},
			ListRefs: strategy.ListRefs{"original": {HostList: "original"}}}}, http.StatusOK, &view)
	if !strings.Contains(legacyJSON, `"hostList":"original"`) {
		t.Fatal("a single saved reference must retain its scalar representation")
	}
	legacyRevision := view.Revision

	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	for name, content := range map[string]string{
		"strategy.txt":     "--name=selected --filter-tcp=443 --ipset=lists/first.txt --ipset=lists/second.txt",
		"lists/first.txt":  "192.0.2.0/24\n",
		"lists/second.txt": "198.51.100.0/24\n",
	} {
		member, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := member.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	view = catalogView{}
	payload := request(http.MethodPost, "/import", map[string]any{"expectedRevision": legacyRevision,
		"preset": strategy.PresetInput{Format: "zip", Name: "Two managed lists", Content: data.Bytes()}}, http.StatusOK, &view)
	if len(view.Catalog.Records) != 2 || !strings.Contains(payload, `"ipSet":["first","second"]`) {
		t.Fatal("the imported strategy must retain two independently editable references")
	}
	var id string
	for key, record := range view.Catalog.Records {
		if record.Name == "Two managed lists" {
			id = key
		}
	}
	before := view.Catalog.Records[id].Definition.Revision
	savedRevision, savedBackup := view.Revision, backup()
	request(http.MethodPost, "", catalogChange{Action: "edit-list", ID: "second", ExpectedRevision: view.Revision,
		List: &strategy.NamedList{Kind: strategy.IPSetKind, Entries: []string{"203.0.113.0/24"}}}, http.StatusOK, &view)
	revision := view.Catalog.Records[id].Definition.Revision
	if before == "" || revision == before {
		t.Fatal("editing the second list must reseal the strategy")
	}
	request(http.MethodPost, "", catalogChange{Action: "delete-list", ID: "second", ExpectedRevision: view.Revision}, http.StatusBadRequest, nil)
	restore(savedBackup)
	view = catalogView{}
	payload = request(http.MethodGet, "", nil, http.StatusOK, &view)
	if view.Revision != savedRevision || !strings.Contains(payload, `"hostList":"original"`) ||
		!strings.Contains(payload, `"ipSet":["first","second"]`) {
		t.Fatal("restoring the saved revision must retain scalar and multi-list references")
	}
	selected := zapretactivation.Validation{Bindings: []zapretactivation.Request{{OutboundRef: "fixture", StrategyRef: id}}}
	if err := catalogstore.LoadSelected(dbsqlite.DB(), &selected); err != nil {
		t.Fatal(err)
	}
	var definition strategy.Strategy
	if err := json.Unmarshal(selected.Definitions[id], &definition); err != nil || definition.Revision != before ||
		len(definition.Profiles) != 1 || definition.Profiles[0].Lists == nil ||
		!slices.Equal(definition.Profiles[0].Lists.IPSet, []string{"192.0.2.0/24", "198.51.100.0/24"}) {
		t.Fatalf("restored activation definition lost its file filters: %+v, %v", definition.Profiles, err)
	}
}
