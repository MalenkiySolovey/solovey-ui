//go:build linux && with_gvisor

package runtime

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	M "github.com/sagernet/sing/common/metadata"
	"golang.org/x/sys/unix"
)

func TestNativeWireGuardFixedPeerUsesDirectDetour(t *testing.T) {
	for _, test := range []struct {
		name          string
		protect, pass bool
	}{{"admitted", true, true}, {"refused", true, false}, {"off", false, true}} {
		t.Run(test.name, func(t *testing.T) {
			direct := map[string]any{"type": "direct", "tag": "peer-egress"}
			if test.protect {
				direct["protect_path"] = witnessNativeProtectSocketDecision(t, unix.IPPROTO_UDP, 1, test.pass)
			}
			clientKey := wireGuardTestKey(t)
			serverKey := wireGuardTestKey(t)
			reservation := wireGuardTestUDP(t)
			serverAddress := reservation.LocalAddr().(*net.UDPAddr).AddrPort()
			_ = reservation.Close()
			echo, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			echoDone := make(chan struct{})
			go func() {
				defer close(echoDone)
				conn, err := echo.AcceptTCP()
				if err == nil {
					defer conn.Close()
					_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
					_, _ = io.Copy(conn, conn)
				}
			}()
			t.Cleanup(func() { _ = echo.Close(); <-echoDone })
			server := map[string]any{
				"type": "wireguard", "tag": "server-wg", "address": "10.91.0.2/32", "listen_port": serverAddress.Port(),
				"private_key": base64.StdEncoding.EncodeToString(serverKey.Bytes()), "workers": 1,
				"peers": []any{map[string]any{"public_key": base64.StdEncoding.EncodeToString(clientKey.PublicKey().Bytes()), "allowed_ips": "10.91.0.1/32"}},
			}
			wireGuardTestCore(t, server, map[string]any{"type": "direct", "tag": "server-egress"})

			relay := wireGuardTestUDP(t)
			relayAddress := relay.LocalAddr().(*net.UDPAddr).AddrPort()
			var sent, received atomic.Int32
			relayDone := make(chan struct{})
			go func() {
				defer close(relayDone)
				var peer netip.AddrPort
				var packet [2048]byte
				for {
					n, source, err := relay.ReadFromUDPAddrPort(packet[:])
					if err != nil {
						return
					}
					if source == serverAddress {
						if peer.IsValid() {
							received.Add(1)
							_, _ = relay.WriteToUDPAddrPort(packet[:n], peer)
						}
					} else {
						peer = source
						sent.Add(1)
						_, _ = relay.WriteToUDPAddrPort(packet[:n], serverAddress)
					}
				}
			}()
			t.Cleanup(func() { _ = relay.Close(); <-relayDone })
			endpoint := map[string]any{
				"type": "wireguard", "tag": "client-wg", "address": "10.91.0.1/32", "detour": "peer-egress",
				"private_key": base64.StdEncoding.EncodeToString(clientKey.Bytes()), "workers": 1,
				"peers": []any{map[string]any{"public_key": base64.StdEncoding.EncodeToString(serverKey.PublicKey().Bytes()), "allowed_ips": "10.91.0.2/32", "address": relayAddress.Addr().String(), "port": relayAddress.Port()}},
			}
			client := wireGuardTestCore(t, endpoint, direct)
			destination := M.ParseSocksaddrHostPort("10.91.0.2", uint16(echo.Addr().(*net.TCPAddr).Port))
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			conn, err := client.DialOutbound(ctx, "client-wg", "tcp", destination)
			if conn != nil {
				defer conn.Close()
			}
			if !test.pass {
				if err == nil || conn != nil {
					t.Fatal("refusal returned a WireGuard stream")
				}
				if err := client.Stop(); err != nil {
					t.Fatal(err)
				}
				if err := relay.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
					t.Fatal(err)
				}
				<-relayDone
				if sent.Load() != 0 {
					t.Fatal("refused WireGuard peer emitted outer UDP")
				}
				return
			}
			if err != nil {
				t.Fatal("dial through WireGuard", err)
			}
			_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
			const marker = "wireguard-fixed-peer"
			if _, err := io.WriteString(conn, marker); err != nil {
				t.Fatal(err)
			}
			response := make([]byte, len(marker))
			if _, err := io.ReadFull(conn, response); err != nil || string(response) != marker {
				t.Fatalf("inner TCP echo: %q, %v", response, err)
			}
			if sent.Load() == 0 || received.Load() == 0 {
				t.Fatal("the declared peer relay did not carry bidirectional outer UDP")
			}
		})
	}
}

func wireGuardTestKey(t *testing.T) *ecdh.PrivateKey {
	t.Helper()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func wireGuardTestUDP(t *testing.T) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func wireGuardTestCore(t *testing.T, endpoint, direct map[string]any) *Core {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"log": map[string]any{"disabled": true}, "endpoints": []any{endpoint}, "outbounds": []any{direct},
	})
	if err != nil {
		t.Fatal(err)
	}
	core := NewCore()
	if err := core.Start(raw); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := core.Stop(); err != nil {
			t.Error(err)
		}
	})
	return core
}
