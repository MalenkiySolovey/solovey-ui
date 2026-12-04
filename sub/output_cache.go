package sub

import (
	canonical "github.com/AviaryDevs/solovey-backend/subscriptions"
	"github.com/AviaryDevs/solovey-ui/service"
)

func init()                         { service.RegisterSubscriptionOutputCacheInvalidator(ClearSubscriptionOutputCache) }
func ClearSubscriptionOutputCache() { canonical.ClearSubscriptionOutputCache() }
