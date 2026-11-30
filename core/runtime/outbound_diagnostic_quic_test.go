//go:build with_quic

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"

	C "github.com/sagernet/sing-box/constant"
	M "github.com/sagernet/sing/common/metadata"
)

func TestDiagnosticQUICRelaysUseScopedStreams(t *testing.T) {
	const principal = 7
	for _, kind := range []string{C.TypeHysteria2, C.TypeTUIC} {
		t.Run(kind, func(t *testing.T) {
			// These relay inbounds bind UDP only. TCP has its own exclusions on Windows.
			reservation, port, err := probeQUICFixturePort("udp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			if err := reservation.Close(); err != nil {
				t.Fatal(err)
			}
			peer := newQUICFixtureOnPort(t, kind, port)
			outbound := map[string]any{
				"type": kind, "tag": "selected", "server": "127.0.0.1", "server_port": peer.port,
				"password": quicFixturePassword,
				"tls": map[string]any{
					"enabled": true, "server_name": "quic-fixture.invalid", "alpn": []string{"h3"},
					"certificate": peer.inbound["tls"].(map[string]any)["certificate"],
				},
			}
			if kind == C.TypeTUIC {
				outbound["uuid"] = fmt.Sprintf("00000000-0000-4000-8000-%012d", principal)
			} else {
				outbound["password"] = fmt.Sprintf("%s%d", quicFixturePassword, principal)
			}
			config, err := json.Marshal(map[string]any{
				"log": map[string]any{"disabled": true},
				"inbounds": []any{
					map[string]any{"type": "http", "tag": "local", "listen": "127.0.0.1"},
				},
				"outbounds": []any{map[string]any{"type": "block", "tag": "blocked"}, outbound},
				"route": map[string]any{
					"rules": []any{map[string]any{"inbound": "local", "action": "route", "outbound": "selected"}},
					"final": "blocked",
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			client := NewCore()
			if err := client.Start(config); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = client.Stop() })
			choices, _ := client.DiagnosticChoices()
			if !slices.Equal(choices, []string{"selected"}) {
				t.Fatalf("diagnostic choices: %v", choices)
			}
			path, err := client.OpenOutboundDiagnostic("selected", "")
			if err != nil || path.TCPMode() != DiagnosticTCPProxyStream || path.SupportsUDP() {
				t.Fatalf("incorrect relay capability: %v", err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			target := peer.echo.Addr().(*net.TCPAddr).AddrPort()
			permit := func(addr netip.Addr) bool { return addr == target.Addr() }
			if _, err := path.DialTCP(ctx, netip.AddrPortFrom(target.Addr(), 443), permit); !errors.Is(err, ErrDiagnosticTarget) {
				t.Fatalf("public diagnostic admitted a loopback target: %v", err)
			}
			// The private fixture exercises the selected dialer with an isolated echo target.
			stream, err := client.dialOutbound(ctx, "selected", "tcp", M.SocksaddrFromNetIP(target), &path)
			if err != nil {
				t.Fatal(err)
			}
			assertDiagnosticStreamEcho(t, ctx, stream)
			if snapshot := peer.parents(t, principal); len(snapshot.Parents) == 0 || snapshot.Parents[0].InboundType != kind {
				t.Fatalf("authenticated loopback relay did not observe the probe: %+v", snapshot.Parents)
			}
			panel, err := client.OpenPanelDiagnostic("local")
			if err != nil {
				t.Fatal(err)
			}
			tunnel, observe, err := panel.dialStream(ctx, target.Addr().String(), target, permit)
			if err != nil {
				t.Fatal(err)
			}
			assertDiagnosticStreamEcho(t, ctx, tunnel)
			if observed := observe(); observed.Err != nil || observed.Egress != "selected" {
				t.Fatalf("unexpected Panel egress: %+v", observed)
			}
		})
	}
}

func assertDiagnosticStreamEcho(t *testing.T, ctx context.Context, stream net.Conn) {
	t.Helper()
	defer stream.Close()
	deadline, _ := ctx.Deadline()
	if err := stream.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	const payload = "diagnostic stream echo"
	if _, err := io.WriteString(stream, payload); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, len(payload))
	if _, err := io.ReadFull(stream, data); err != nil || string(data) != payload {
		t.Fatalf("relay stream echo: %q, %v", data, err)
	}
}
