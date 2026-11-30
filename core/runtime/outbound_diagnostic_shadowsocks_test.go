package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"testing"
	"time"

	M "github.com/sagernet/sing/common/metadata"
)

func TestDiagnosticShadowsocksUsesNativeStreamAndDatagramPaths(t *testing.T) {
	const password = "blockcheck-loopback-fixture"
	portReservation := panelDiagnosticTrap(t, net.IPv4(127, 0, 0, 1), 0)
	port := portReservation.Addr().(*net.TCPAddr).Port
	if err := portReservation.Close(); err != nil {
		t.Fatal(err)
	}
	server := NewCore()
	peerConfig := fmt.Appendf(nil, `{"log":{"disabled":true},"inbounds":[{"type":"shadowsocks","tag":"peer","listen":"127.0.0.1","listen_port":%d,"method":"aes-128-gcm","password":%q}],"outbounds":[{"type":"direct","tag":"peer-direct"}]}`, port, password)
	if err := server.Start(peerConfig); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Stop() })
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.URL.Path != "/proof" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(origin.Close)
	tcpTarget := origin.Listener.Addr().(*net.TCPAddr).AddrPort()

	for _, tc := range []struct{ name, options string }{
		{"packet", ""},
		{"udp-over-tcp", `,"udp_over_tcp":{"enabled":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := NewCore()
			config := fmt.Appendf(nil, `{"log":{"disabled":true},"outbounds":[{"type":"block","tag":"blocked"},{"type":"shadowsocks","tag":"selected","server":"127.0.0.1","server_port":%d,"method":"aes-128-gcm","password":%q%s}],"route":{"final":"blocked"}}`, port, password, tc.options)
			if err := client.Start(config); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = client.Stop() })
			choices, _ := client.DiagnosticChoices()
			if !slices.Equal(choices, []string{"selected"}) {
				t.Fatalf("diagnostic choices: %v", choices)
			}
			path, err := client.OpenOutboundDiagnostic("selected", "")
			if err != nil || path.TCPMode() != DiagnosticTCPProxyStream || !path.SupportsUDP() {
				t.Fatalf("incorrect Shadowsocks capability: %v", err)
			}
			permit := func(netip.Addr) bool { return true }
			if _, err := path.DialTCP(t.Context(), netip.AddrPortFrom(tcpTarget.Addr(), 80), permit); !errors.Is(err, ErrDiagnosticTarget) {
				t.Fatalf("public TCP diagnostic admitted the fixture address: %v", err)
			}
			if _, err := path.DialUDP(t.Context(), netip.AddrPortFrom(tcpTarget.Addr(), 3478), permit); !errors.Is(err, ErrDiagnosticTarget) {
				t.Fatalf("public UDP diagnostic admitted the fixture address: %v", err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			deadline, _ := ctx.Deadline()
			// The two fixture dials use the selected diagnostic adapter with
			// literal loopback targets after checking the public policy above.
			stream, err := client.dialOutbound(ctx, "selected", "tcp", M.SocksaddrFromNetIP(tcpTarget), &path)
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			if err := stream.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(stream, "HEAD /proof HTTP/1.0\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
			response := make([]byte, len("HTTP/1.0 204"))
			if _, err := io.ReadFull(stream, response); err != nil || string(response) != "HTTP/1.0 204" {
				t.Fatalf("selected stream response: %q, %v", response, err)
			}
			peer, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			target := peer.LocalAddr().(*net.UDPAddr).AddrPort()
			packet, err := client.dialOutbound(ctx, "selected", "udp", M.SocksaddrFromNetIP(target), &path)
			if err != nil {
				t.Fatal(err)
			}
			defer packet.Close()
			if packet.RemoteAddr().String() != target.String() {
				t.Fatalf("reported UDP peer: %s", packet.RemoteAddr())
			}
			if err := packet.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			if err := peer.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			request := bytes.Repeat([]byte{0x53}, 1200)
			if n, err := packet.Write(request); n != len(request) || err != nil {
				t.Fatalf("datagram send: %d bytes, %v", n, err)
			}
			var data [1200]byte
			n, from, err := peer.ReadFromUDP(data[:])
			if err != nil || !bytes.Equal(data[:n], request) {
				t.Fatalf("peer received %d bytes, %v", n, err)
			}
			if _, err := peer.WriteToUDP(data[:n], from); err != nil {
				t.Fatal(err)
			}
			if n, err := packet.Read(data[:]); err != nil || !bytes.Equal(data[:n], request) {
				t.Fatalf("datagram reply: %d bytes, %v", n, err)
			}
		})
	}
}
