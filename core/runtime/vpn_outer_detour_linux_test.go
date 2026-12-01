//go:build linux && shtorm_extended && with_quic && with_gvisor && with_openvpn && with_openconnect

package runtime

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestNativeVPNOuterDetour(t *testing.T) {
	for _, transport := range []struct {
		name     string
		protocol int
	}{
		{"openvpn-tcp", unix.IPPROTO_TCP},
		{"openvpn-udp", unix.IPPROTO_UDP},
		{"openconnect-https", unix.IPPROTO_TCP},
	} {
		t.Run(transport.name, func(t *testing.T) {
			for _, mode := range []string{"admitted", "refused", "off"} {
				t.Run(mode, func(t *testing.T) {
					out := map[string]any{"type": "direct", "tag": "outer"}
					var observed <-chan struct{}
					if mode != "off" {
						path, first := witnessNativeProtectSocketDecision(t, transport.protocol, 1, mode == "admitted")
						out["protect_path"] = path
						observed = first
					}
					fixture := makeVPNOuterPeer(t, transport.name)
					fixture.endpoint["tag"] = "vpn"
					fixture.endpoint["detour"] = "outer"
					raw, err := json.Marshal(map[string]any{
						"log": map[string]any{"disabled": true}, "endpoints": []any{fixture.endpoint}, "outbounds": []any{out},
					})
					if err != nil {
						t.Fatal(err)
					}
					core := NewCore()
					t.Cleanup(func() {
						if err := core.Stop(); err != nil {
							t.Error(err)
						}
					})
					if err := core.Start(raw); err != nil {
						t.Fatal(err)
					}
					if mode == "refused" {
						select {
						case <-observed:
						case <-time.After(5 * time.Second):
							t.Fatal("the selected detour did not offer an outer descriptor for refusal")
						}
						select {
						case <-fixture.reached:
							t.Fatal("refused descriptor did not prevent contacting the outer peer")
						case <-time.After(1500 * time.Millisecond):
						}
						t.Log("observed a refused pre-connect descriptor and no outer exchange")
						return
					}
					select {
					case <-fixture.reached:
						t.Log("controlled peer received the first outer protocol exchange")
					case <-time.After(5 * time.Second):
						t.Fatal("the selected detour did not reach the controlled outer peer")
					}
				})
			}
		})
	}
}

type vpnOuterPeer struct {
	endpoint map[string]any
	reached  <-chan struct{}
}

// These peers observe only the first outer protocol exchange. They do not
// establish an OpenVPN tunnel or authorize an OpenConnect session.
func makeVPNOuterPeer(t *testing.T, transport string) vpnOuterPeer {
	t.Helper()
	reached := make(chan struct{}, 1)
	mark := func() {
		select {
		case reached <- struct{}{}:
		default:
		}
	}
	if transport == "openconnect-https" {
		peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			mark()
			w.WriteHeader(http.StatusForbidden)
		}))
		t.Cleanup(peer.Close)
		ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: peer.Certificate().Raw})
		return vpnOuterPeer{map[string]any{
			"type": "openconnect", "server": peer.URL, "no_udp": true,
			"tls": map[string]any{"certificate_authority": []string{string(ca)}, "system_trust_disabled": true},
		}, reached}
	}
	var port int
	network := "tcp"
	done := make(chan struct{})
	if transport == "openvpn-tcp" {
		peer, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		port = peer.Addr().(*net.TCPAddr).Port
		t.Cleanup(func() { _ = peer.Close(); <-done })
		go func() {
			defer close(done)
			conn, err := peer.AcceptTCP()
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			var frame [3]byte
			if _, err := io.ReadFull(conn, frame[:]); err == nil {
				mark()
			}
		}()
	} else {
		network = "udp"
		peer, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		port = peer.LocalAddr().(*net.UDPAddr).Port
		t.Cleanup(func() { _ = peer.Close(); <-done })
		go func() {
			defer close(done)
			var packet [2048]byte
			if n, _, err := peer.ReadFromUDP(packet[:]); err == nil && n > 0 {
				mark()
			}
		}()
	}
	return vpnOuterPeer{map[string]any{
		"type": "openvpn-client", "network": network, "server": "127.0.0.1", "server_port": port,
		"mode": "tls", "username": "fixture", "password": "loopback", "data_ciphers": []string{"AES-256-GCM"},
		"tls": map[string]any{"certificate": []string{vpnOuterTestCA(t)}},
	}, reached}
}

func vpnOuterTestCA(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}
