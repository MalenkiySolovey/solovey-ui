//go:build with_quic

package runtime

import (
	"bytes"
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
	for _, tc := range []struct {
		name, kind, relayMode string
		packetStream          bool
	}{
		{name: "hysteria2", kind: C.TypeHysteria2},
		{name: "tuic-native", kind: C.TypeTUIC},
		{name: "tuic-quic-relay", kind: C.TypeTUIC, relayMode: "quic"},
		{name: "tuic-udp-over-stream", kind: C.TypeTUIC, packetStream: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kind := tc.kind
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
				if tc.relayMode != "" {
					outbound["udp_relay_mode"] = tc.relayMode
				}
				if tc.packetStream {
					outbound["udp_over_stream"] = true
				}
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
			if err != nil || path.TCPMode() != DiagnosticTCPProxyStream || path.SupportsUDP() != tc.packetStream {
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
			if tc.packetStream {
				assertDiagnosticQUICDatagramEcho(t, ctx, client, path)
				// Recreate the same tag as native UDP, then as UDP over stream.
				// Diagnostic capability follows the current object in this generation.
				for _, packetStream := range []bool{false, true} {
					if err := client.RemoveOutbound("selected"); err != nil {
						t.Fatal(err)
					}
					outbound["udp_over_stream"] = packetStream
					updated, err := json.Marshal(outbound)
					if err != nil {
						t.Fatal(err)
					}
					if err := client.AddOutbound(updated); err != nil {
						t.Fatal(err)
					}
					if err := path.Current(); !errors.Is(err, ErrStaleGeneration) {
						t.Fatalf("superseded diagnostic path is still current: %v", err)
					}
					path, err = client.OpenOutboundDiagnostic("selected", "")
					if err != nil || path.SupportsUDP() != packetStream {
						t.Fatalf("replaced TUIC path has incorrect datagram capability: %v", err)
					}
				}
				assertDiagnosticQUICDatagramEcho(t, ctx, client, path)
			}
		})
	}
}

func assertDiagnosticQUICDatagramEcho(t *testing.T, ctx context.Context, client *Core, path OutboundDiagnostic) {
	t.Helper()
	peer, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	target := peer.LocalAddr().(*net.UDPAddr).AddrPort()
	conn, err := client.dialOutbound(ctx, "selected", "udp", M.SocksaddrFromNetIP(target), &path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if err := peer.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	request := bytes.Repeat([]byte{0x43}, 1200)
	if n, err := conn.Write(request); err != nil || n != len(request) {
		t.Fatalf("relay packet write: %d bytes, %v", n, err)
	}
	var data [1200]byte
	n, from, err := peer.ReadFromUDP(data[:])
	if err != nil || !bytes.Equal(data[:n], request) {
		t.Fatalf("selected target got %d bytes, %v", n, err)
	}
	if _, err := peer.WriteToUDP(data[:n], from); err != nil {
		t.Fatal(err)
	}
	if n, err := conn.Read(data[:]); err != nil || !bytes.Equal(data[:n], request) {
		t.Fatalf("relay packet reply: %d bytes, %v", n, err)
	}
	if err := conn.SetWriteDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(request); err == nil {
		t.Fatal("packet write continued past its deadline")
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
