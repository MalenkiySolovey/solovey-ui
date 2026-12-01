package service

import (
	"runtime"

	configidentity "github.com/MalenkiySolovey/solovey-ui/config/identity"
	coreprovider "github.com/MalenkiySolovey/solovey-ui/core/provider"
	opsdiagnostics "github.com/MalenkiySolovey/solovey-ui/internal/ops/diagnostics"
)

// SupportDiagnosticsBundle is the allowlisted export for sharing outside the panel.
// The authenticated live report remains the source of detailed diagnostics.
type SupportDiagnosticsBundle struct {
	Schema string                   `json:"schema"`
	Report SupportDiagnosticsReport `json:"report"`
}

type SupportDiagnosticsReport struct {
	GeneratedAt    int64                            `json:"generatedAt"`
	ProductVersion string                           `json:"productVersion"`
	Platform       string                           `json:"platform"`
	Provider       string                           `json:"provider"`
	Health         opsdiagnostics.Health            `json:"health"`
	Checks         map[string]opsdiagnostics.Status `json:"checks"`
	LogCounts      map[string]int                   `json:"logCounts"`
}

func (s *DiagnosticsService) SupportBundle() SupportDiagnosticsBundle {
	return SupportDiagnosticsBundle{
		Schema: "solovey.diagnostics-support/v1",
		Report: supportDiagnosticsReport(s.Report()),
	}
}

func supportDiagnosticsReport(report DiagnosticsReport) SupportDiagnosticsReport {
	export := SupportDiagnosticsReport{
		GeneratedAt:    report.GeneratedAt,
		ProductVersion: configidentity.GetVersion(),
		Platform:       runtime.GOOS + "/" + runtime.GOARCH,
		Provider:       coreprovider.Current().ID,
		Checks:         make(map[string]opsdiagnostics.Status),
		LogCounts:      make(map[string]int),
	}
	var statuses []opsdiagnostics.Check
	for _, check := range report.Checks {
		switch check.Status {
		case opsdiagnostics.StatusOK, opsdiagnostics.StatusWarn, opsdiagnostics.StatusFail:
			statuses = append(statuses, opsdiagnostics.Check{Status: check.Status})
		default:
			continue
		}
		switch check.Key {
		case "core_runtime", "core_running", "database", "config_build", "config_parse", "naive_outbound_build_tag", "web_port", "sub_port":
			export.Checks[check.Key] = check.Status
		}
	}
	export.Health = opsdiagnostics.SummarizeChecks(statuses)
	for _, level := range []string{"debug", "info", "notice", "warning", "error", "critical"} {
		if count := report.LogInsights.ByLevel[level]; count > 0 {
			export.LogCounts[level] = count
		}
	}
	return export
}
