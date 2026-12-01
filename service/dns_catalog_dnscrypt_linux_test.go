//go:build linux && shtorm_extended

package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"testing"
	"time"

	corebox "github.com/MalenkiySolovey/solovey-ui/core/box"
	"github.com/MalenkiySolovey/solovey-ui/core/registry"
	"github.com/ameshkov/dnscrypt/v2"
	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	sbservice "github.com/sagernet/sing/service"
)

func TestDNSCatalogDNSCryptThroughExplicitDirect(t *testing.T) {
	const queryName, answer, outgoingIP = "catalog.example.", "192.0.2.42", "127.0.0.2"
	keys, err := dnscrypt.GenerateResolverConfig("catalog.fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	keys.CertificateTTL = time.Minute
	cert, err := keys.CreateCert()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	stamp, err := keys.CreateStamp(listener.LocalAddr().String())
	if err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	seen := make(chan netip.Addr, 1)
	server := &dnscrypt.Server{
		ProviderName: keys.ProviderName, ResolverCert: cert,
		Handler: dnsCryptFixtureHandler(func(w dnscrypt.ResponseWriter, question *dns.Msg) error {
			if len(question.Question) != 1 || question.Question[0].Name != queryName || question.Question[0].Qtype != dns.TypeA {
				return errors.New("unexpected fixture question")
			}
			peer := w.RemoteAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
			select {
			case seen <- peer:
			default:
			}
			response := new(dns.Msg).SetReply(question)
			response.Answer = []dns.RR{&dns.A{
				Hdr: dns.RR_Header{Name: queryName, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
				A:   net.ParseIP(answer).To4(),
			}}
			return w.WriteMsg(response)
		}),
	}
	done := make(chan error, 1)
	go func() { done <- server.ServeUDP(listener) }()
	t.Cleanup(func() {
		_ = listener.Close()
		if err := <-done; err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("DNSCrypt fixture: %v", err)
		}
	})

	// The named Direct has an observable source address unlike the default.
	// This is a real Core socket and resolver, without an installed broker.
	config := fmt.Appendf(nil, `{
		"log":{"disabled":true},
		"dns":{"servers":[{"type":"sdns","tag":"crypt","stamp":%q,"detour":"selected"}],"final":"crypt"},
		"outbounds":[{"type":"direct","tag":"ordinary"},{"type":"direct","tag":"selected","inet4_bind_address":%q}],
		"route":{"final":"ordinary"}
	}`, stamp.String(), outgoingIP)
	ctx := registry.Context(t.Context())
	var options option.Options
	if err := options.UnmarshalJSONContext(ctx, config); err != nil {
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
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	query := new(dns.Msg).SetQuestion(queryName, dns.TypeA)
	response, err := sbservice.FromContext[adapter.DNSRouter](ctx).Exchange(queryCtx, query, adapter.DNSQueryOptions{})
	if err != nil || response == nil || len(response.Answer) != 1 {
		t.Fatalf("DNSCrypt exchange failed: %v, %v", response, err)
	}
	if rr, ok := response.Answer[0].(*dns.A); !ok || rr.A.String() != answer {
		t.Fatalf("unexpected DNSCrypt answer: %v", response.Answer)
	}
	select {
	case peer := <-seen:
		if peer != netip.MustParseAddr(outgoingIP) {
			t.Fatalf("DNSCrypt used the wrong socket source: %v", peer)
		}
	default:
		t.Fatal("the controlled DNSCrypt resolver did not observe a query")
	}
}

type dnsCryptFixtureHandler func(dnscrypt.ResponseWriter, *dns.Msg) error

func (handler dnsCryptFixtureHandler) ServeDNS(w dnscrypt.ResponseWriter, r *dns.Msg) error {
	return handler(w, r)
}
