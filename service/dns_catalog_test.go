package service

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	dbsqlite "github.com/MalenkiySolovey/solovey-backend/storage/sqlite"
	corebox "github.com/MalenkiySolovey/solovey-ui/core/box"
	"github.com/MalenkiySolovey/solovey-ui/core/registry"
	"github.com/MalenkiySolovey/solovey-ui/internal/singbox/validation"
	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	sbservice "github.com/sagernet/sing/service"
)

// The DNS catalog contributes normal editor values. Check representative shapes
// through the persistence and runtime projection owners on the selected Core.
func TestDNSCatalogValuesSurviveSaveAndRuntimeProjection(t *testing.T) {
	settings := initSettingTestDB(t)
	servers := []json.RawMessage{
		json.RawMessage(`{"type":"udp","tag":"bootstrap","server":"127.0.0.1","server_port":1053}`),
		json.RawMessage(`{"type":"udp","tag":"dns-udp","server":"192.0.2.1","server_port":53}`),
		json.RawMessage(`{"type":"tcp","tag":"dns-tcp","server":"2001:db8::1","server_port":53}`),
		json.RawMessage(`{"type":"tls","tag":"dns-tls","server":"resolver.example","server_port":853,"domain_resolver":"bootstrap","tls":{"enabled":true,"server_name":"resolver.example"}}`),
		json.RawMessage(`{"type":"https","tag":"dns-https","server":"2001:db8::2","server_port":4443,"path":"/filter/dns-query/","tls":{"enabled":true,"server_name":"resolver.example"}}`),
	}
	// This direct DNSCrypt stamp has a documentation address and a fixture key.
	crypt := json.RawMessage(`{"type":"sdns","tag":"dns-sdns","stamp":"sdns://AQAAAAAAAAAADDE5Mi4wLjIuMTo1MyAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA9mLmRuc2NyeXB0LnRlc3Q"}`)
	makeConfig := func(selected []json.RawMessage) string {
		t.Helper()
		encoded, err := json.Marshal(selected)
		if err != nil {
			t.Fatal(err)
		}
		return `{"dns":{"servers":` + string(encoded) + `,"final":"bootstrap","rules":[{"domain":["fixture.example"],"action":"route","server":"bootstrap"}]},"route":{"default_domain_resolver":"bootstrap"}}`
	}
	sdnsAvailable := registry.Resolve("dns", "sdns").Available()
	if sdnsAvailable {
		servers = append(servers, crypt)
	}
	if err := settings.SetConfig(makeConfig(servers)); err != nil {
		t.Fatal(err)
	}
	stored, err := settings.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	projection, err := NewSingBoxConfigBuilder(nil).BuildCandidateProjectionFromDB(dbsqlite.DB(), "", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := validation.ValidateConfig(projection.Config); err != nil {
		t.Fatal(err)
	}
	for _, raw := range [][]byte{[]byte(stored), projection.Config} {
		var cfg struct {
			DNS struct {
				Servers []map[string]json.RawMessage `json:"servers"`
				Final   string                       `json:"final"`
				Rules   []json.RawMessage            `json:"rules"`
			} `json:"dns"`
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.DNS.Final != "bootstrap" || len(cfg.DNS.Servers) != len(servers) || len(cfg.DNS.Rules) != 1 {
			t.Fatalf("DNS configuration drifted: %s", raw)
		}
		for i, want := range servers {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(want, &fields); err != nil {
				t.Fatal(err)
			}
			for key, value := range fields {
				var gotValue, wantValue any
				if json.Unmarshal(cfg.DNS.Servers[i][key], &gotValue) != nil || json.Unmarshal(value, &wantValue) != nil {
					t.Fatalf("failed to decode DNS server %d field %s", i, key)
				}
				if !reflect.DeepEqual(gotValue, wantValue) {
					t.Fatalf("DNS server %d field %s = %v, want %v", i, key, gotValue, wantValue)
				}
			}
		}
	}
	if !sdnsAvailable {
		if err := settings.SetConfig(makeConfig(append(servers, crypt))); err == nil {
			t.Fatal("unsupported DNSCrypt candidate was saved")
		}
		if after, err := settings.GetConfig(); err != nil || after != stored {
			t.Fatal("failed DNSCrypt admission changed the saved configuration")
		}
	}
}

func TestDNSCatalogDoHThroughCore(t *testing.T) {
	t.Run("fixed address", func(t *testing.T) { testDNSCatalogDoH(t, false) })
	t.Run("hostname with explicit bootstrap", func(t *testing.T) { testDNSCatalogDoH(t, true) })
}

func testDNSCatalogDoH(t *testing.T, named bool) {
	const serverName, requestPath = "resolver.example.com", "/test/dns-query/"
	const queryName, address = "catalog.example.", "192.0.2.42"
	settings := initSettingTestDB(t)
	var expectedHost string
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.URL.Path != requestPath || req.TLS.ServerName != serverName ||
			req.Host != expectedHost || req.Header.Get("Content-Type") != "application/dns-message" {
			http.Error(w, "unexpected DoH request", http.StatusBadRequest)
			return
		}
		packet, err := io.ReadAll(http.MaxBytesReader(w, req.Body, 512))
		var query dns.Msg
		if err != nil || query.Unpack(packet) != nil || len(query.Question) != 1 || query.Question[0].Name != queryName || query.Question[0].Qtype != dns.TypeA {
			http.Error(w, "unexpected DNS question", http.StatusBadRequest)
			return
		}
		reply := new(dns.Msg).SetReply(&query)
		reply.Answer = []dns.RR{&dns.A{
			Hdr: dns.RR_Header{Name: queryName, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
			A:   net.ParseIP(address).To4(),
		}}
		wire, err := reply.Pack()
		if err != nil {
			http.Error(w, "fixture response could not be encoded", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(wire)
	}))
	t.Cleanup(server.Close)
	_, rawPort, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil {
		t.Fatal(err)
	}
	expectedHost = net.JoinHostPort(serverName, rawPort)
	server.StartTLS()
	// Trust the fixture certificate only for this transport. The server still
	// has to present a valid certificate for the catalog's URL hostname.
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	resolver := map[string]any{
		"type": "https", "tag": "catalog-doh", "server": "127.0.0.1", "server_port": port, "path": requestPath,
		"tls": map[string]any{"enabled": true, "server_name": serverName, "certificate": string(ca)},
	}
	servers := []any{resolver}
	var bootstrapHit atomic.Bool
	if named {
		packetConn, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = packetConn.Close() })
		bootstrap := &dns.Server{PacketConn: packetConn, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, query *dns.Msg) {
			reply := new(dns.Msg).SetReply(query)
			if len(query.Question) == 1 && query.Question[0].Name == serverName+"." && query.Question[0].Qtype == dns.TypeA {
				bootstrapHit.Store(true)
				reply.Answer = []dns.RR{&dns.A{
					Hdr: dns.RR_Header{Name: serverName + ".", Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
					A:   net.IPv4(127, 0, 0, 1),
				}}
			}
			_ = w.WriteMsg(reply)
		})}
		go func() { _ = bootstrap.ActivateAndServe() }()
		t.Cleanup(func() { _ = bootstrap.Shutdown() })
		bootstrapPort := packetConn.LocalAddr().(*net.UDPAddr).Port
		servers = append([]any{map[string]any{
			"type": "udp", "tag": "bootstrap", "server": "127.0.0.1", "server_port": bootstrapPort,
		}}, servers...)
		resolver["server"] = serverName
		resolver["domain_resolver"] = map[string]string{"server": "bootstrap", "strategy": "ipv4_only"}
	}
	config, err := json.Marshal(map[string]any{
		"log": map[string]bool{"disabled": true},
		"dns": map[string]any{"servers": servers, "final": "catalog-doh"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.SetConfig(string(config)); err != nil {
		t.Fatal(err)
	}
	projection, err := NewSingBoxConfigBuilder(nil).BuildCandidateProjectionFromDB(dbsqlite.DB(), "", true)
	if err != nil {
		t.Fatal(err)
	}
	ctx := registry.Context(context.Background())
	var options option.Options
	if err := options.UnmarshalJSONContext(ctx, projection.Config); err != nil {
		t.Fatal(err)
	}
	instance, err := corebox.NewBox(corebox.Options{Context: ctx, Options: options})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = instance.Close() })
	if err := instance.Start(); err != nil {
		t.Fatal(err)
	}
	query := new(dns.Msg).SetQuestion(queryName, dns.TypeA)
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	reply, err := sbservice.FromContext[adapter.DNSRouter](ctx).Exchange(queryCtx, query, adapter.DNSQueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if named && !bootstrapHit.Load() {
		t.Fatal("hostname was not resolved through the selected bootstrap")
	}
	if len(reply.Answer) != 1 {
		t.Fatalf("expected one fixture answer, got %v", reply.Answer)
	}
	if result, ok := reply.Answer[0].(*dns.A); !ok || result.A.String() != address {
		t.Fatalf("unexpected fixture answer: %v", reply.Answer[0])
	}
}
