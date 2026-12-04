package api

import (
	realtimehttp "github.com/AviaryDevs/solovey-backend/http/realtime"
	"github.com/AviaryDevs/solovey-backend/realtime"
	dbhooks "github.com/AviaryDevs/solovey-backend/storage/hooks"
	"github.com/AviaryDevs/solovey-ui/service"
	"github.com/gin-gonic/gin"
)

func init() {
	dbhooks.RegisterResetHook("api.ws_tokens", func() { _ = realtimehttp.ResetTokens() })
	service.RegisterWSTokenInvalidationHook("api.ws_tokens", realtimehttp.ResetTokens)
}

func (a *ApiService) realtimeHandler() *realtimehttp.Handler {
	return &realtimehttp.Handler{
		SettingService: &a.SettingService,
		LoginUser:      GetLoginUser,
		RemoteIP:       getRemoteIp,
		SessionBinding: realtimeSessionBinding,
		SessionValid:   realtimeSessionValid,
		Scope:          realtimeScopeFromContext,
		Audit:          a.recordAudit,
		JSONObj:        jsonObj,
		JSONMsg:        jsonMsg,
	}
}

func realtimeScopeFromContext(c *gin.Context) realtime.Scope {
	switch c.GetString(apiTokenScopeKey) {
	case "":
		return realtime.ScopeAdmin
	case string(realtime.ScopeAdmin):
		return realtime.ScopeAdmin
	case string(realtime.ScopeRead):
		return realtime.ScopeRead
	case string(realtime.ScopeWrite):
		return realtime.ScopeWrite
	case string(realtime.ScopeObservability):
		return realtime.ScopeObservability
	default:
		return realtime.ScopeRead
	}
}
