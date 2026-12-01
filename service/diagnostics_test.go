package service

import (
	"encoding/json"
	"strings"
	"testing"

	coreruntime "github.com/MalenkiySolovey/solovey-ui/core/runtime"
	opsdiagnostics "github.com/MalenkiySolovey/solovey-ui/internal/ops/diagnostics"
	"github.com/MalenkiySolovey/solovey-ui/logger"
)

func TestSummarizeDiagnosticChecks(t *testing.T) {
	healthy := opsdiagnostics.SummarizeChecks([]opsdiagnostics.Check{
		{Status: opsdiagnostics.StatusOK},
		{Status: opsdiagnostics.StatusOK},
	})
	if healthy.Status != "healthy" || healthy.Counts["ok"] != 2 {
		t.Fatalf("healthy summary = %#v", healthy)
	}

	degraded := opsdiagnostics.SummarizeChecks([]opsdiagnostics.Check{
		{Status: opsdiagnostics.StatusOK},
		{Status: opsdiagnostics.StatusWarn},
	})
	if degraded.Status != "degraded" || degraded.Counts["warn"] != 1 {
		t.Fatalf("degraded summary = %#v", degraded)
	}

	down := opsdiagnostics.SummarizeChecks([]opsdiagnostics.Check{
		{Status: opsdiagnostics.StatusWarn},
		{Status: opsdiagnostics.StatusFail},
	})
	if down.Status != "down" || down.Counts["fail"] != 1 {
		t.Fatalf("down summary = %#v", down)
	}
}

func TestDiagnosticsReportBuildsExpectedSections(t *testing.T) {
	initSettingTestDB(t)
	runtime := NewRuntime(coreruntime.NewCore())
	replaceDefaultRuntimeForTest(t, runtime)

	report := (&DiagnosticsService{Runtime: runtime}).Report()
	if report.GeneratedAt == 0 {
		t.Fatal("generatedAt is empty")
	}
	if len(report.Checks) == 0 {
		t.Fatal("diagnostic checks are empty")
	}
	if report.Health.Counts["fail"] == 0 {
		t.Fatalf("core is not started in this test, so the report should surface at least one failure: %#v", report.Health)
	}
	if report.Database == nil || report.Settings == nil || report.Logs == nil || report.System == nil {
		t.Fatalf("report sections missing: %#v", report)
	}
	if _, ok := report.Settings["webPort"]; !ok {
		t.Fatalf("settings snapshot missing webPort: %#v", report.Settings)
	}
	for _, sensitiveKey := range []string{"webPath", "webURI", "subPath", "subURI"} {
		if _, ok := report.Settings[sensitiveKey]; ok {
			t.Fatalf("settings snapshot exposed sensitive route key %q: %#v", sensitiveKey, report.Settings)
		}
	}
	if !hasDiagnosticCheck(report.Checks, "config_parse") {
		t.Fatalf("report missing config_parse check: %#v", report.Checks)
	}
}

func TestDiagnosticsBundleRedactsLastError(t *testing.T) {
	initSettingTestDB(t)
	runtime := NewRuntime(coreruntime.NewCore())
	const canary = "synthetic-diagnostics-secret"
	logger.Error("diagnostic export fixture subToken=" + canary)
	server := NewServerService(runtime)
	before, err := server.GetLogEntriesFiltered("1", "error", "panel", "diagnostic export fixture", "")
	if err != nil || len(before) != 1 {
		t.Fatalf("failed to read the synthetic log entry: %v", err)
	}

	bundle := (&DiagnosticsService{Runtime: runtime}).Bundle()
	last := bundle.Report.LogInsights.LastError
	if last == nil || !strings.Contains(last.Message, "diagnostic export fixture") {
		t.Fatal("the diagnostic bundle did not include the expected log insight")
	}
	data, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), canary) || !strings.Contains(last.Message, "subToken=[redacted]") {
		t.Fatal("diagnostic bundle did not redact the last error insight")
	}
	after, err := server.GetLogEntriesFiltered("1", "error", "panel", "diagnostic export fixture", "")
	if err != nil || len(after) != 1 || after[0].Message != before[0].Message {
		t.Fatalf("redacting a diagnostic bundle unexpectedly changed the live log: %v", err)
	}
}

func TestSupportDiagnosticsReportOmitsOperatorData(t *testing.T) {
	const private = "private-diagnostics-fixture.example.test"
	entry := opsdiagnostics.LogEntry{Source: private, Message: private, Hint: private, Signals: []string{private}}
	input := DiagnosticsReport{
		GeneratedAt: 1,
		Checks: []opsdiagnostics.Check{
			{Key: "database", Status: opsdiagnostics.StatusOK, Title: private, Message: private, Details: map[string]any{"target": private}},
			{Key: private, Status: opsdiagnostics.StatusFail},
			{Key: "config_parse", Status: opsdiagnostics.Status(private)},
		},
		System:      map[string]any{"sys": map[string]any{"hostName": private, "ipv4": []string{"192.0.2.77"}}},
		Settings:    map[string]any{"webDomain": private, "webListen": "192.0.2.77"},
		Logs:        map[string][]string{"recentErrors": {private}},
		LogInsights: opsdiagnostics.LogInsights{LastError: &entry, ByLevel: map[string]int{"error": 2, private: 3}, ByCategory: map[string]int{private: 3}},
	}
	result := supportDiagnosticsReport(input)
	if result.GeneratedAt != 1 || result.Health.Status != "down" || result.Health.Counts["fail"] != 1 ||
		len(result.Checks) != 1 || result.Checks["database"] != opsdiagnostics.StatusOK || result.LogCounts["error"] != 2 {
		t.Fatalf("support export lost diagnostic facts: %#v", result)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), private) || strings.Contains(string(raw), "192.0.2.77") {
		t.Fatal("support export exposed synthetic operator data")
	}
	if input.LogInsights.LastError.Message != private || input.Settings["webDomain"] != private {
		t.Fatal("export changed the live report")
	}
}

func TestRedactDiagnosticText(t *testing.T) {
	raw := `Authorization: Bearer core-secret-token password="admin-pass" subToken=abc123 https://example.test/?token=raw&ok=1`
	redacted := opsdiagnostics.RedactText(raw)
	for _, forbidden := range []string{"core-secret-token", "admin-pass", "abc123", "token=raw"} {
		if redacted == raw || strings.Contains(redacted, forbidden) {
			t.Fatalf("diagnostic redaction leaked %q: %s", forbidden, redacted)
		}
	}
	for _, expected := range []string{"Authorization: Bearer [redacted]", `password=[redacted]`, "subToken=[redacted]", "token=[redacted]"} {
		if !strings.Contains(redacted, expected) {
			t.Fatalf("diagnostic redaction missing %q: %s", expected, redacted)
		}
	}
}

func hasDiagnosticCheck(checks []opsdiagnostics.Check, key string) bool {
	for _, check := range checks {
		if check.Key == key {
			return true
		}
	}
	return false
}
