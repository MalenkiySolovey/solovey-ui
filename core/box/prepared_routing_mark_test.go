package box

import (
	"context"
	"testing"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service"
)

func TestPreparedRoutingMarkUsesOnlyAdmittedConstruction(t *testing.T) {
	const mark = 0x40000000
	network := &prepareMarkTestNetwork{options: adapter.NetworkOptions{RoutingMark: mark, DomainResolver: "resolver", BindInterface: "wan"}}
	ctx := service.ContextWith[adapter.NetworkManager](context.Background(), network)
	marks := PreparedRoutingMarks{"selected": "/run/proof/socket"}
	options := &option.DirectOutboundOptions{}
	options.ProtectPath = marks["selected"]
	var retained context.Context
	if err := marks.createOutbound(ctx, network, "selected", options, func(dialCtx context.Context) error {
		retained = dialCtx
		actual := service.FromContext[adapter.NetworkManager](dialCtx).DefaultOptions()
		if got := service.FromContext[adapter.NetworkManager](ctx).DefaultOptions().RoutingMark; got != mark {
			t.Fatalf("shared network manager mark changed to %#x", got)
		}
		if actual.RoutingMark != 0 || actual.DomainResolver != "resolver" || actual.BindInterface != "wan" {
			t.Fatalf("unexpected selected dialer defaults: %+v", actual)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := service.FromContext[adapter.NetworkManager](retained); got != network {
		t.Fatal("constructor context kept the routing mark override")
	}
	if err := marks.createOutbound(ctx, network, "ordinary", options, func(dialCtx context.Context) error {
		if service.FromContext[adapter.NetworkManager](dialCtx) != network {
			t.Fatal("unselected outbound received the routing mark override")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	options.ProtectPath = "/run/proof/stale"
	if err := marks.createOutbound(ctx, network, "selected", options, func(context.Context) error {
		t.Fatal("selected dialer constructed with a different handoff path")
		return nil
	}); err == nil {
		t.Fatal("accepted stale socket handoff")
	}
}

type prepareMarkTestNetwork struct {
	adapter.NetworkManager
	options adapter.NetworkOptions
}

func (m *prepareMarkTestNetwork) DefaultOptions() adapter.NetworkOptions { return m.options }
