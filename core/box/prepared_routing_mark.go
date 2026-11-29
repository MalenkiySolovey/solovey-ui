package box

import (
	"context"
	"errors"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service"
)

// PreparedRoutingMarks maps outbound tags to the broker handoff paths whose
// grants already include the effective mark. It is never read from JSON.
type PreparedRoutingMarks map[string]string

func (m PreparedRoutingMarks) createOutbound(ctx context.Context, manager adapter.NetworkManager, tag string, options any, create func(context.Context) error) error {
	path := m[tag]
	if path == "" || manager.DefaultOptions().RoutingMark == 0 {
		return create(ctx)
	}
	wrapper, ok := options.(option.DialerOptionsWrapper)
	if !ok {
		return errors.New("prepared routing mark requires an outbound dialer")
	}
	dial := wrapper.TakeDialerOptions()
	if dial.ProtectPath != path || dial.RoutingMark != 0 || dial.Detour != "" {
		return errors.New("prepared routing mark does not match the outbound socket handoff")
	}
	outboundCtx := service.ContextWith[adapter.NetworkManager](service.ExtendContext(ctx), &preparedMarkNetwork{manager})
	// DefaultDialer reads its defaults at construction. Later lookups from
	// this context must see the ordinary manager again.
	defer service.MustRegister(outboundCtx, manager)
	return create(outboundCtx)
}

type preparedMarkNetwork struct{ adapter.NetworkManager }

func (n *preparedMarkNetwork) DefaultOptions() adapter.NetworkOptions {
	options := n.NetworkManager.DefaultOptions()
	// The broker writes the effective mark and the generation bits together.
	// Applying the inherited mark in the capless dialer would abort before handoff.
	options.RoutingMark = 0
	return options
}
