package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-ui/logger"
)

func TestSupportDiagnosticsBundleRequiresAuthorizationAndOmitsLogText(t *testing.T) {
	router := newAPIV2TokenTestRouter(t)
	const target = "private-support-test.example.test"
	const bundlePath = "/apiv2/diagnostics/bundle"
	logger.Error("diagnostic fixture could not connect to " + target)

	request := func(path, token string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		result := httptest.NewRecorder()
		router.ServeHTTP(result, req)
		return result
	}
	if denied := request(bundlePath+"?view=support", ""); denied.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated support request = %d, want 401", denied.Code)
	}
	const token = "legacy-token"
	local := request(bundlePath, token)
	if local.Code != http.StatusOK || !strings.Contains(local.Body.String(), target) {
		t.Fatal("the authenticated detailed bundle lost its log excerpt")
	}
	shared := request(bundlePath+"?view=support", token)
	if shared.Code != http.StatusOK || strings.Contains(shared.Body.String(), target) {
		t.Fatal("the support bundle exposed the synthetic target or did not succeed")
	}
	var reply struct {
		Success bool `json:"success"`
		Object  struct {
			Schema string `json:"schema"`
			Report struct {
				LogCounts map[string]int `json:"logCounts"`
			} `json:"report"`
		} `json:"obj"`
	}
	if err := json.Unmarshal(shared.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if !reply.Success || reply.Object.Schema != "solovey.diagnostics-support/v1" || reply.Object.Report.LogCounts["error"] < 1 {
		t.Fatal("the support bundle lost its schema or the diagnostic log count")
	}
}
