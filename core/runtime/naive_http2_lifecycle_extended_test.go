//go:build shtorm_extended

package runtime

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"

	"golang.org/x/net/http2"
)

func TestNaiveHTTP2CoreRestartsOnSamePort(t *testing.T) {
	reservation, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reservation.Addr().(*net.TCPAddr)
	if err := reservation.Close(); err != nil {
		t.Fatal(err)
	}
	config := []byte(fmt.Sprintf(`{"log":{"disabled":true},"inbounds":[{"type":"naive","tag":"naive-http2","listen":"127.0.0.1","listen_port":%d,"network":"tcp","users":[{"username":"fixture","password":"loopback-only"}]}]}`, address.Port))
	core := NewCore()
	t.Cleanup(func() {
		if err := core.Stop(); err != nil {
			t.Error(err)
		}
	})
	transport := &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, address string, _ *tls.Config) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	for range 2 {
		before := core.managerGeneration
		if err := core.Start(config); err != nil {
			t.Fatal(err)
		}
		if core.managerGeneration <= before {
			t.Fatal("start did not establish a fresh Core generation")
		}
		// Wait for the listener to serve HTTP/2, without relying on proxy routing.
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address.String(), nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := response.Body.Close(); err != nil {
			t.Fatal(err)
		}
		if response.ProtoMajor != 2 || response.StatusCode != http.StatusBadRequest {
			t.Fatalf("unexpected response from the Naive listener: %s %s", response.Proto, response.Status)
		}
		transport.CloseIdleConnections()
		if err := core.Stop(); err != nil {
			t.Fatal(err)
		}
		if core.lifecycleState != "stopped" {
			t.Fatalf("unexpected Core lifecycle after stop: %s", core.lifecycleState)
		}
	}
}
