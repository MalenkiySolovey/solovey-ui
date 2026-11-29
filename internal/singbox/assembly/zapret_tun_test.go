package assembly

import (
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"

	entityoutbounds "github.com/MalenkiySolovey/solovey-ui/internal/entities/outbounds"
	"github.com/sagernet/sing-tun"
)

func TestZapretTUNProjection(t *testing.T) {
	const managed = `{"type":"tun","tag":"ingress","interface_name":"svzap-tun0","address":["192.0.2.1/30"],"mtu":1500,"stack":"gvisor","dns_mode":"disabled"}`
	const normal = `{"type":"tun","tag":"another","interface_name":"normal-tun"}`
	managed6 := strings.Replace(managed, "192.0.2.1/30", "fd71:1::1/64", 1)
	choose := func(address, stack string, bound bool, options ...string) error {
		inbounds := make([]json.RawMessage, 0, len(options))
		for _, value := range options {
			inbounds = append(inbounds, json.RawMessage(value))
		}
		request, err := installedZapretTUNRequest(inbounds, bound)
		if request != nil && (request.Tag != "ingress" || request.Address.String() != address || request.Stack != stack || request.MTU != 1500) {
			t.Fatalf("unexpected admission request: %+v", request)
		}
		return err
	}
	if err := choose("", "", false, normal); err != nil {
		t.Fatalf("unbound ordinary TUN changed: %v", err)
	}
	for _, input := range []struct {
		bound bool
		rows  []string
	}{
		{false, []string{managed}},
		{true, []string{normal}},
		{true, []string{managed, normal}},
		{true, []string{strings.Replace(managed, `"192.0.2.1/30"`, `"192.0.2.1/30","fd71:1::1/64"`, 1)}},
		{true, []string{strings.Replace(managed, "192.0.2.1/30", "::ffff:192.0.2.1/120", 1)}},
		{true, []string{strings.Replace(managed, "192.0.2.1/30", "fe80::1/64", 1)}},
		{true, []string{strings.Replace(managed, `"stack":`, `"auto_route":true,"stack":`, 1)}},
		{true, []string{strings.Replace(managed, `"stack":`, `"file_descriptor":4,"stack":`, 1)}},
		{true, []string{strings.NewReplacer("gvisor", "system", "192.0.2.1/30", "192.0.2.2/30").Replace(managed)}},
		{true, []string{strings.NewReplacer("gvisor", "mixed", "fd71:1::1/64", "fd71:1::1/128").Replace(managed6)}},
	} {
		if err := choose("", "", input.bound, input.rows...); !errors.Is(err, entityoutbounds.ErrZapretPacketPathUnqualified) {
			t.Fatalf("unsafe TUN candidate was not rejected: %+v, err=%v", input, err)
		}
	}
	for _, candidate := range []struct{ address, stack, options string }{
		{"192.0.2.1/30", "gvisor", managed}, {"fd71:1::1/64", "gvisor", managed6},
		{"192.0.2.1/30", "system", strings.Replace(managed, "gvisor", "system", 1)},
		{"fd71:1::1/64", "mixed", strings.Replace(managed6, "gvisor", "mixed", 1)},
	} {
		err := choose(candidate.address, candidate.stack, true, candidate.options)
		if runtime.GOOS == "linux" && (candidate.stack == "system" || tun.WithGVisor) {
			if err != nil {
				t.Fatal(err)
			}
		} else if !errors.Is(err, entityoutbounds.ErrZapretPacketPathUnqualified) {
			t.Fatalf("missing Linux TUN stack capability was accepted: %v", err)
		}
	}
}
