//go:build linux && !minimal

package privilegedbroker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-host/network/intent"
	"github.com/MalenkiySolovey/solovey-ui/internal/zapretactivation"
	packetfilter "github.com/MalenkiySolovey/solovey-ui/network/nftables"
	"github.com/MalenkiySolovey/solovey-ui/network/planner"
	"github.com/google/nftables"
)

type testNativeTrace struct{ io.Writer }

func TestInstalledZapretRoutingMarkRequiresHostDelegation(t *testing.T) {
	const mark = uint32(0x40000000)
	profile := installedZapretProfile{RoutingMarks: []uint32{mark, mark | 1}}
	for _, tc := range []struct {
		mark uint32
		want string
	}{
		{0, ""}, {mark, ""}, {0x80000000, "does not delegate"}, {mark | 1, "overlaps Zapret"},
	} {
		binding := zapretactivation.Request{Dial: zapretactivation.DialBinding{RoutingMark: tc.mark}}
		err := profile.verifyDialBindings([]zapretactivation.Request{binding}, 0)
		if tc.want == "" && err != nil || tc.want != "" && (!errors.Is(err, errZapretDialBinding) || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("routing mark %#x returned %v, want %q", tc.mark, err, tc.want)
		}
	}
}

func TestInstalledZapretReplyHookOrdering(t *testing.T) {
	input := func(table, name string, priority int32) *nftables.Chain {
		return &nftables.Chain{Table: &nftables.Table{Name: table, Family: nftables.TableFamilyINet},
			Name: name, Hooknum: nftables.ChainHookInput, Priority: nftables.ChainPriorityRef(nftables.ChainPriority(priority))}
	}
	check := func(replies, hasDeny bool, verify func(context.Context) error, chains ...*nftables.Chain) error {
		return checkZapretHookInventory(t.Context(), chains, nil, replies, hasDeny, false, verify)
	}
	early := input("ordinary", "filter", 0)
	late := input("foreign", "overlap", packetfilter.ZapretReplyPrecheckPriority)
	terminal := input("foreign", "after_guard", packetfilter.ZapretReplyGuardPriority+1)
	if err := check(true, false, nil, early); err != nil {
		t.Fatalf("ordinary INPUT should remain independent: %v", err)
	}
	if err := check(false, false, nil, early, late, terminal); err != nil {
		t.Fatalf("outgoing-only preflight must not gate foreign INPUT: %v", err)
	}
	for _, chain := range []*nftables.Chain{late, terminal, input(planner.ZapretDenyTable, "deny_unadmitted_reply", packetfilter.ZapretReplyGuardPriority)} {
		if err := check(true, false, nil, early, chain); !errors.Is(err, errZapretReplyHook) {
			t.Fatalf("conflicting or unowned INPUT hook %s accepted: %v", chain.Name, err)
		}
	}
	retained := input(planner.ZapretDenyTable, "deny_unadmitted_reply", packetfilter.ZapretReplyGuardPriority)
	live := input(planner.ZapretInstalledTable, "verify_reply", packetfilter.ZapretReplyGuardPriority-1)
	if err := check(true, true, nil, early, retained); err != nil {
		t.Fatalf("matching hook with retained evidence rejected: %v", err)
	}
	if err := check(true, true, nil, early, retained, live); !errors.Is(err, errZapretReplyHook) {
		t.Fatalf("unverified live table accepted: %v", err)
	}
	verifyErr := errors.New("live owner changed")
	if err := check(true, true, func(context.Context) error { return verifyErr }, early, retained, live); !errors.Is(err, verifyErr) {
		t.Fatalf("live table verification was skipped: %v", err)
	}
}

func TestInstalledZapretKernelTUNReservesOnlyApprovalHooks(t *testing.T) {
	scope := &planner.ZapretTUNScope{LocalTCP: netip.MustParseAddr("192.0.2.1")}
	input := func(table, name string, priority int32) *nftables.Chain {
		return &nftables.Chain{Table: &nftables.Table{Name: table, Family: nftables.TableFamilyINet},
			Name: name, Hooknum: nftables.ChainHookInput, Priority: nftables.ChainPriorityRef(nftables.ChainPriority(priority))}
	}
	check := func(hasDeny bool, verify func(context.Context) error, chains ...*nftables.Chain) error {
		return checkZapretHookInventory(t.Context(), chains, scope, false, hasDeny, false, verify)
	}
	if err := check(false, nil, input("foreign", "early", -152), input("foreign", "late", -148)); err != nil {
		t.Fatalf("unrelated INPUT hooks rejected: %v", err)
	}
	for _, priority := range []int32{-151, -150, -149} {
		if err := check(false, nil, input("foreign", "collision", priority)); !errors.Is(err, errZapretTUNProfile) {
			t.Fatalf("conflicting INPUT priority %d accepted: %v", priority, err)
		}
	}
	retained := input(planner.ZapretDenyTable, "deny_tun_input", -149)
	if err := check(false, nil, retained); !errors.Is(err, errZapretTUNProfile) {
		t.Fatalf("unowned deny hook accepted: %v", err)
	}
	live := input(planner.ZapretInstalledTable, "scoped_tun_tcp", -150)
	verify := errors.New("live owner changed")
	if err := check(true, func(context.Context) error { return verify }, retained, live); !errors.Is(err, verify) {
		t.Fatalf("live owner verification skipped: %v", err)
	}
}

func (t testNativeTrace) MatchedProfiles(binding int) []string {
	if binding == 0 {
		return []string{"http-a"}
	}
	return nil
}

func TestInstalledZapretObserveReturnsOnlyVerifiedGeneration(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	peer := PeerIdentity{UID: 1000, Revision: strings.Repeat("1", 64)}
	id := strings.Repeat("2", 64)
	input, err := json.Marshal(zapretactivation.BatchIdentity{BatchID: id})
	if err != nil {
		t.Fatal(err)
	}
	owner := installedZapret{active: &installedZapretPath{
		ctx: ctx, peer: peer.Revision, uid: peer.UID, queue: 401, trace: testNativeTrace{io.Discard},
		grant: zapretactivation.BatchGrant{BatchID: id, Bindings: []zapretactivation.Grant{{
			Request:          zapretactivation.Request{OutboundRef: "a", StrategyRef: "strategy"},
			StrategyRevision: strings.Repeat("3", 64),
		}, {
			Request:          zapretactivation.Request{OutboundRef: "b", StrategyRef: "another"},
			StrategyRevision: strings.Repeat("4", 64),
		}}},
		verify: func(context.Context) error { return nil },
	}}
	value, err := owner.observe(ctx, Request{Payload: input}, peer)
	got, ok := value.([]zapretactivation.AppliedBinding)
	if err != nil || !ok || len(got) != 2 || got[0].Queue != 401 || got[0].OutboundRef != "a" ||
		got[0].NativeMatches == nil || !slices.Equal(got[0].NativeMatches.Profiles, []string{"http-a"}) ||
		got[1].OutboundRef != "b" || got[1].NativeMatches == nil || len(got[1].NativeMatches.Profiles) != 0 {
		t.Fatalf("wrong active queue or profile observations: %+v, %v", value, err)
	}
	owner.active.grant.BatchID = strings.Repeat("5", 64)
	if value, err := owner.observe(ctx, Request{Payload: input}, peer); err == nil || value != nil {
		t.Fatalf("retired generation returned profile observations: %+v, %v", value, err)
	}
	owner.active.grant.BatchID = id
	owner.active.verify = func(context.Context) error { return errZapretSocket }
	if value, err := owner.observe(ctx, Request{Payload: input}, peer); err == nil || value != nil {
		t.Fatalf("observation reported an unverified queue: %+v, %v", value, err)
	}
	owner.active.verify = func(context.Context) error { return context.DeadlineExceeded }
	value, err = owner.observe(ctx, Request{Payload: input}, peer)
	var publicErr *PublicError
	if value != nil || !errors.As(err, &publicErr) || publicErr.Code != CodeDeadline {
		t.Fatalf("observation deadline was not classified separately: %+v, %v", value, err)
	}
}

func TestInstalledZapretDNSRequiresFamilyAndEffectiveQUICProfile(t *testing.T) {
	strategies := InstalledZapretStrategies{
		Families: []planner.ZapretFamilies{{
			IPv4: planner.ZapretPorts{TCP: []uint16{443}, UDP: []uint16{443}},
			IPv6: planner.ZapretPorts{TCP: []uint16{443}, UDP: []uint16{443}},
		}},
		HandlesQUIC: func(binding int, ipv6 bool, port uint16) bool { return binding == 0 && ipv6 && port == 443 },
	}
	for _, tc := range []struct {
		family              zapretactivation.DNSFamily
		ipv6, quic, allowed bool
	}{
		{zapretactivation.DNSFamilyIPv4, true, false, true},
		{zapretactivation.DNSFamilyIPv4, true, true, false},
		{zapretactivation.DNSFamilyIPv6, true, true, true},
		{zapretactivation.DNSFamilyIPv6, false, true, false},
		{zapretactivation.DNSFamilyIPv6, false, false, false},
		{zapretactivation.DNSFamilyFromProfile, true, true, false},
		{zapretactivation.DNSFamilyFromProfile, true, false, true},
	} {
		need := zapretactivation.DNSPathRequirement{Family: tc.family, Port: 443, QUIC: tc.quic}
		if strategies.handlesDNS(0, tc.ipv6, need) != tc.allowed {
			t.Errorf("incorrect protected DNS coverage for %+v, ipv6=%t", need, tc.ipv6)
		}
	}
}

func TestInstalledZapretPlainUDPIncludesTCPRetry(t *testing.T) {
	need := zapretactivation.DNSPathRequirement{Family: zapretactivation.DNSFamilyIPv4, Port: 53, PlainUDP: true}
	strategies := InstalledZapretStrategies{Families: []planner.ZapretFamilies{{IPv4: planner.ZapretPorts{UDP: []uint16{53}}}}}
	if strategies.handlesDNS(0, false, need) {
		t.Fatal("UDP without TCP retry was admitted")
	}
	strategies.Families[0].IPv4.TCP = []uint16{53}
	if !strategies.handlesDNS(0, false, need) {
		t.Fatal("UDP and same-port TCP retry were not admitted")
	}
	need.QUIC = true
	if strategies.handlesDNS(0, false, need) {
		t.Fatal("ambiguous plain/QUIC request was admitted")
	}
}

func TestInstalledZapretDatagramDNSRequiresItsUDPPort(t *testing.T) {
	const port = 8443
	strategies := InstalledZapretStrategies{Families: []planner.ZapretFamilies{{
		IPv4: planner.ZapretPorts{TCP: []uint16{port}},
		IPv6: planner.ZapretPorts{UDP: []uint16{port}},
	}}}
	for _, tc := range []struct {
		name string
		need zapretactivation.DNSPathRequirement
		ipv6 bool
		want bool
	}{
		{"TCP is not UDP", zapretactivation.DNSPathRequirement{Port: port, Family: zapretactivation.DNSFamilyIPv4, DatagramOnly: true}, true, false},
		{"UDP only", zapretactivation.DNSPathRequirement{Port: port, Family: zapretactivation.DNSFamilyIPv6, DatagramOnly: true}, true, true},
		{"IPv6 disabled", zapretactivation.DNSPathRequirement{Port: port, Family: zapretactivation.DNSFamilyIPv6, DatagramOnly: true}, false, false},
		{"wrong port", zapretactivation.DNSPathRequirement{Port: port + 1, Family: zapretactivation.DNSFamilyIPv6, DatagramOnly: true}, true, false},
		{"ambiguous QUIC", zapretactivation.DNSPathRequirement{Port: port, Family: zapretactivation.DNSFamilyIPv6, DatagramOnly: true, QUIC: true}, true, false},
		{"ambiguous retry", zapretactivation.DNSPathRequirement{Port: port, Family: zapretactivation.DNSFamilyIPv6, DatagramOnly: true, PlainUDP: true}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := zapretactivation.Validation{Bindings: []zapretactivation.Request{{OutboundRef: "direct"}},
				DNS: map[string][]zapretactivation.DNSPathRequirement{"direct": {tc.need}}}
			err := strategies.verifyDNSRequirements(t.Context(), tc.ipv6, input)
			if tc.want && err != nil || !tc.want && (!errors.Is(err, errZapretDNSCoverage) || !strings.Contains(err.Error(), "must cover UDP on DNS port")) {
				t.Fatalf("UDP-only admission for %+v: %v", tc.need, err)
			}
		})
	}
}

func TestInstalledZapretDNSCoverageBeyond64UsesExistingScope(t *testing.T) {
	const first, last = 1000, 1064
	strategies := InstalledZapretStrategies{Families: []planner.ZapretFamilies{{
		IPv4: planner.ZapretPorts{TCPRanges: []intent.PortInterval{{First: first, Last: last}}},
	}}}
	var needs []zapretactivation.DNSPathRequirement
	for port := uint16(first); port <= last; port++ {
		needs = append(needs, zapretactivation.DNSPathRequirement{Port: port, Family: zapretactivation.FamilyIPv4})
	}
	input := zapretactivation.Validation{
		Bindings: []zapretactivation.Request{{OutboundRef: "direct"}},
		DNS:      map[string][]zapretactivation.DNSPathRequirement{"direct": needs},
	}
	if err := strategies.verifyDNSRequirements(t.Context(), false, input); err != nil {
		t.Fatalf("65 covered requirements were rejected: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := strategies.verifyDNSRequirements(ctx, false, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled coverage check continued: %v", err)
	}
	for _, tc := range []struct {
		name string
		need zapretactivation.DNSPathRequirement
		want string
	}{
		{"adjacent port", zapretactivation.DNSPathRequirement{Port: last + 1, Family: zapretactivation.FamilyIPv4}, "port 1065"},
		{"other family", zapretactivation.DNSPathRequirement{Port: last, Family: zapretactivation.FamilyIPv6}, "family 6"},
		{"plain UDP", zapretactivation.DNSPathRequirement{Port: last, Family: zapretactivation.FamilyIPv4, PlainUDP: true}, "UDP and its TCP retry"},
		{"QUIC", zapretactivation.DNSPathRequirement{Port: last, Family: zapretactivation.FamilyIPv4, QUIC: true}, "QUIC true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := input
			input.DNS = map[string][]zapretactivation.DNSPathRequirement{"direct": append(slices.Clone(needs), tc.need)}
			if err := strategies.verifyDNSRequirements(t.Context(), true, input); !errors.Is(err, errZapretDNSCoverage) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("uncovered requirement accepted or misreported: %v", err)
			}
		})
	}

	input.DNS["not-selected"] = needs
	if err := strategies.verifyDNSRequirements(t.Context(), false, input); !errors.Is(err, errZapretDNSCoverage) {
		t.Fatalf("unselected outbound was admitted: %v", err)
	}
	delete(input.DNS, "not-selected")
	input.Bindings[0].Outer.Kind = "http"
	if err := strategies.verifyDNSRequirements(t.Context(), false, input); !errors.Is(err, errZapretDNSCoverage) {
		t.Fatalf("DNS requirements on a proxy outer socket were admitted: %v", err)
	}
}

func TestInstalledZapretCompactRangesKeepDNSAndProxyScope(t *testing.T) {
	strategies := InstalledZapretStrategies{Families: []planner.ZapretFamilies{{
		IPv4: planner.ZapretPorts{TCPRanges: []intent.PortInterval{{First: 40, Last: 500}},
			UDPRanges: []intent.PortInterval{{First: 53, Last: 53}, {First: 400, Last: 450}}},
		IPv6: planner.ZapretPorts{TCPRanges: []intent.PortInterval{{First: 443, Last: 500}}},
	}}}
	plain := zapretactivation.DNSPathRequirement{Family: zapretactivation.DNSFamilyIPv4, Port: 53, PlainUDP: true}
	quic := zapretactivation.DNSPathRequirement{Family: zapretactivation.DNSFamilyIPv4, Port: 443, QUIC: true}
	if !strategies.handlesDNS(0, true, plain) || strategies.handlesDNS(0, true, quic) {
		t.Fatal("the compact scope lost TCP-retry coverage or admitted UDP alone as a QUIC strategy")
	}
	strategies.HandlesQUIC = func(binding int, ipv6 bool, port uint16) bool { return binding == 0 && !ipv6 && port == 443 }
	if !strategies.handlesDNS(0, true, quic) {
		t.Fatal("QUIC in the admitted span with actual native action was rejected")
	}
	need := zapretactivation.OuterSocket{Kind: "http", Family: zapretactivation.FamilyIPv4, Port: 40}
	if !strategies.handlesOuter(0, true, need) {
		t.Fatal("TCP interval start was omitted")
	}
	need.Family = zapretactivation.FamilyIPv6
	if strategies.handlesOuter(0, true, need) {
		t.Fatal("accepting IPv4 widened IPv6")
	}
	need.Family, need.Port = zapretactivation.FamilyIPv4, 501
	if strategies.handlesOuter(0, true, need) {
		t.Fatal("admitting the right endpoint of the interval admitted the next port")
	}
}

func TestInstalledZapretMieruPortCoverageMatchesSelectedTransport(t *testing.T) {
	strategies := InstalledZapretStrategies{Families: []planner.ZapretFamilies{{
		IPv4: planner.ZapretPorts{TCPRanges: []intent.PortInterval{{First: 100, Last: 105}}, UDP: []uint16{100, 101, 103}},
		IPv6: planner.ZapretPorts{UDPRanges: []intent.PortInterval{{First: 100, Last: 103}}},
	}}}
	need := zapretactivation.OuterSocket{Kind: "mieru", Family: zapretactivation.FamilyIPv4,
		Network: zapretactivation.OuterTCP, PortRanges: []intent.PortInterval{{First: 100, Last: 103}}}
	if !strategies.handlesOuter(0, true, need) {
		t.Fatal("complete IPv4 TCP coverage was refused")
	}
	need.Network = zapretactivation.OuterUDP
	if strategies.handlesOuter(0, true, need) {
		t.Fatal("accepted IPv4 UDP with port 102 uncovered")
	}
	need.Family = zapretactivation.FamilyIPv6
	if !strategies.handlesOuter(0, true, need) || strategies.handlesOuter(0, false, need) {
		t.Fatal("IPv6 UDP coverage ignored the installed IPv6 capability")
	}
	need.Family = zapretactivation.FamilyFromProfile
	if strategies.handlesOuter(0, true, need) {
		t.Fatal("IPv6 UDP coverage masked the IPv4 gap for a domain endpoint")
	}
	need.PortRanges = []intent.PortInterval{{First: 100, Last: 101}, {First: 103, Last: 103}}
	if !strategies.handlesOuter(0, true, need) {
		t.Fatal("unused gap between configured Mieru ports affected coverage")
	}
}

func TestInstalledZapretOuterCoverageUsesTransportPortAndFamily(t *testing.T) {
	strategies := InstalledZapretStrategies{Families: []planner.ZapretFamilies{{
		IPv4: planner.ZapretPorts{TCP: []uint16{3128, 8388}, UDP: []uint16{443, 8388}},
		IPv6: planner.ZapretPorts{UDP: []uint16{443}},
	}}}
	for _, tc := range []struct {
		need       zapretactivation.OuterSocket
		ipv6, want bool
	}{
		{zapretactivation.OuterSocket{Kind: "http", Port: 3128, Family: zapretactivation.FamilyIPv4}, true, true},
		{zapretactivation.OuterSocket{Kind: "snell", Port: 3128, Family: zapretactivation.FamilyIPv4}, true, true},
		{zapretactivation.OuterSocket{Kind: "snell", Port: 443, Family: zapretactivation.FamilyIPv4}, false, false},
		{zapretactivation.OuterSocket{Kind: "http", Port: 3128}, true, false},
		{zapretactivation.OuterSocket{Kind: "http", Port: 443}, false, false},
		{zapretactivation.OuterSocket{Kind: "hysteria2", Port: 3128}, false, false},
		{zapretactivation.OuterSocket{Kind: "hysteria2", Port: 443}, true, true},
		{zapretactivation.OuterSocket{Kind: "hysteria2", Port: 443, Family: zapretactivation.FamilyIPv6}, false, false},
		{zapretactivation.OuterSocket{Kind: "selector", Port: 443}, true, false},
		{zapretactivation.OuterSocket{Kind: "vless", Port: 443, Network: zapretactivation.OuterTCP}, true, false},
		{zapretactivation.OuterSocket{Kind: "vless", Port: 443, Network: zapretactivation.OuterUDP}, true, true},
		{zapretactivation.OuterSocket{Kind: "tuic", Port: 3128, Family: zapretactivation.FamilyIPv4}, true, false},
		{zapretactivation.OuterSocket{Kind: "tuic", Port: 443, Family: zapretactivation.FamilyIPv6}, true, true},
		{zapretactivation.OuterSocket{Kind: "naive", Port: 3128, Family: zapretactivation.FamilyIPv4, Network: zapretactivation.OuterTCP}, true, true},
		{zapretactivation.OuterSocket{Kind: "naive", Port: 443, Family: zapretactivation.FamilyIPv4, Network: zapretactivation.OuterUDP}, true, true},
		{zapretactivation.OuterSocket{Kind: "naive", Port: 443, Family: zapretactivation.FamilyIPv4, Network: zapretactivation.OuterTCP}, true, false},
		{zapretactivation.OuterSocket{Kind: "naive", Port: 443, Family: zapretactivation.FamilyIPv6, Network: zapretactivation.OuterUDP}, true, false},
		{zapretactivation.OuterSocket{Kind: "shadowsocks", Port: 3128, Network: zapretactivation.OuterTCPUDP}, false, false},
		{zapretactivation.OuterSocket{Kind: "shadowsocks", Port: 443, Network: zapretactivation.OuterTCPUDP}, false, false},
		{zapretactivation.OuterSocket{Kind: "shadowsocks", Port: 443, Network: zapretactivation.OuterUDP}, false, true},
		{zapretactivation.OuterSocket{Kind: "shadowsocks", Port: 3128, Network: zapretactivation.OuterUDP}, false, false},
		{zapretactivation.OuterSocket{Kind: "shadowsocks", Port: 8388, Network: zapretactivation.OuterTCPUDP}, false, true},
		{zapretactivation.OuterSocket{Kind: "shadowsocks", Port: 8388, Network: zapretactivation.OuterTCPUDP}, true, false},
	} {
		if got := strategies.handlesOuter(0, tc.ipv6, tc.need); got != tc.want {
			t.Errorf("outer=%+v ipv6=%t got=%t want=%t", tc.need, tc.ipv6, got, tc.want)
		}
	}
}

func TestInstalledZapretHysteria2HopCoverage(t *testing.T) {
	strategies := InstalledZapretStrategies{Families: []planner.ZapretFamilies{{
		IPv4: planner.ZapretPorts{UDPRanges: []intent.PortInterval{{First: 1000, Last: 60000}, {First: 61000, Last: 65535}}},
		IPv6: planner.ZapretPorts{UDP: []uint16{8443, 8444}},
	}}}
	need := zapretactivation.OuterSocket{Kind: "hysteria2", Family: zapretactivation.FamilyIPv4,
		PortRanges: []intent.PortInterval{{First: 2000, Last: 55000}, {First: 65534, Last: 65535}}}
	if !strategies.handlesOuter(0, true, need) {
		t.Fatal("complete compact hop coverage was refused")
	}
	need.PortRanges[0].Last = 61001
	if strategies.handlesOuter(0, true, need) {
		t.Fatal("an uncovered port between covered endpoints was admitted")
	}
	need.Family, need.PortRanges = zapretactivation.FamilyFromProfile, []intent.PortInterval{{First: 8443, Last: 8444}}
	if !strategies.handlesOuter(0, true, need) {
		t.Fatal("complete coverage in both families was refused")
	}
	need.PortRanges[0].Last = 8445
	if strategies.handlesOuter(0, true, need) || !strategies.handlesOuter(0, false, need) {
		t.Fatal("family-less server must cover the hop ranges on both enabled families")
	}
}

func TestInstalledZapretUDPHopCoveragePublicRejection(t *testing.T) {
	if !errors.Is(errZapretUDPHopScope, errZapretOuterScope) {
		t.Fatal("UDP hop coverage must be classified as an outer transport validation failure")
	}
	code, detail := publicFailure(Failure(CodeValidation, errZapretUDPHopScope.Error()))
	response := failureResponse(Request{}, code, detail)
	if response.Code != CodeValidation || !strings.Contains(response.Message, "must cover all configured UDP hops") {
		t.Fatalf("broker returned no usable hop coverage reason: %+v", response)
	}
}

func TestInstalledZapretSecondSocketRollback(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires a disposable root-owned Unix socket directory")
	}
	root, err := os.MkdirTemp("/run", "zapret-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(root) })
	const gid = 65534
	if err := os.Chown(root, 0, gid); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o750); err != nil {
		t.Fatal(err)
	}
	first, second := strings.Repeat("1", 64), strings.Repeat("2", 64)
	blocked := zapretSocketPath(root, second)
	if err := os.WriteFile(blocked, []byte("unowned witness"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(blocked) })
	endpoints, err := bindZapretSocketBatch(t.Context(), root, gid, []ZapretSocketGrant{{Generation: first}, {Generation: second}})
	for _, endpoint := range endpoints {
		_ = endpoint.close()
	}
	if err == nil || !strings.Contains(err.Error(), "Zapret socket 2: socket generation path for Zapret is not vacant") || len(endpoints) != 0 {
		t.Fatalf("expected failure only after member 1 bound: %v", err)
	}
	if _, err := os.Lstat(zapretSocketPath(root, first)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("member 1 was not rolled back: %v", err)
	}
	if got, err := os.ReadFile(blocked); err != nil || string(got) != "unowned witness" {
		t.Fatalf("rollback touched the foreign path: %q, %v", got, err)
	}
}

func TestInstalledZapretCatalogAuthority(t *testing.T) {
	root := json.RawMessage(`{"id":"operator"}`)
	const ref = zapretactivation.ManagedStrategyPrefix + "tls"
	managed := json.RawMessage(`{"id":"` + ref + `"}`)
	profile := installedZapretProfile{OutboundRefs: []string{"a", "b"}, Strategies: []json.RawMessage{root}}
	input := zapretactivation.Validation{Bindings: []zapretactivation.Request{
		{OutboundRef: "a", StrategyRef: "operator"}, {OutboundRef: "b", StrategyRef: ref},
	}, Definitions: map[string]json.RawMessage{ref: managed}}
	if _, err := profile.selectStrategies(input); err == nil {
		t.Fatal("editor delegation must be explicit")
	}
	profile.AllowManagedStrategies = true
	got, err := profile.selectStrategies(input)
	if err != nil || string(got[0]) != string(root) || string(got[1]) != string(managed) {
		t.Fatalf("authorized mixed catalog: %s %v", got, err)
	}
	input.Definitions["operator"] = managed
	if _, err := profile.selectStrategies(input); err == nil {
		t.Fatal("attempt to replace a root-owned strategy")
	}
	delete(input.Definitions, "operator")
	input.Bindings[1].OutboundRef = "foreign"
	if _, err := profile.selectStrategies(input); err == nil {
		t.Fatal("editor delegated the outbound allowlist")
	}
	input.Bindings[1].OutboundRef = "b"
	delete(input.Definitions, ref)
	if _, err := profile.selectStrategies(input); err == nil {
		t.Fatal("missing editor strategy admitted")
	}
}
