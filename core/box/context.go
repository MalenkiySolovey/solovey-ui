package box

import (
	"context"

	"github.com/AviaryDevs/solovey-ui/core/inboundidentity"

	"github.com/AviaryDevs/solovey-ui/core/tracker"

	"github.com/sagernet/sing-box/option"
)

type Options struct {
	IdentityBindings []inboundidentity.Binding
	PreparedTUN      *PreparedTUN
	RoutingMarks     PreparedRoutingMarks
	option.Options
	Context    context.Context
	IPObserver tracker.IPObserver
}
