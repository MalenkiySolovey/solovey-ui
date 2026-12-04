package api

import (
	confighttp "github.com/AviaryDevs/solovey-ui/api/config"
	telemetryhttp "github.com/AviaryDevs/solovey-ui/api/telemetry"
)

func (a *ApiService) coreTelemetryHandler() *telemetryhttp.Handler {
	return telemetryhttp.NewHandler(a.telemetryDeps())
}

func (a *ApiService) telemetryDeps() telemetryhttp.Deps {
	return telemetryhttp.Deps{
		StatsService:           a.StatsService,
		ServerService:          a.ServerService,
		DiagnosticsService:     a.DiagnosticsService,
		DoctorService:          a.DoctorService,
		AuditService:           a.AuditService,
		Update:                 a.Update,
		RequireScope:           a.requireTokenScopeAny,
		JSONObj:                jsonObj,
		JSONMsg:                jsonMsg,
		Hostname:               getHostname,
		ValidateTarget:         confighttp.ValidateOutboundCheckTarget,
		LoginUser:              GetLoginUser,
		RequireAuditAdminScope: a.requireAuditAdminScope,
		Actor:                  requestActor,
		RemoteIP:               getRemoteIp,
		CheckAuditRateLimit:    checkAuditEndpointRateLimit,
		AuditRateLimitKey:      auditEndpointRateLimitKey,
		AuditRateLimitWindow:   auditEndpointRateLimitWindow,
		Audit:                  a.recordAudit,
	}
}
