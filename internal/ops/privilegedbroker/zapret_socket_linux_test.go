//go:build linux && !minimal && zapretproof

package privilegedbroker

import (
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MalenkiySolovey/solovey-host/hostref"
	"github.com/MalenkiySolovey/solovey-host/network/intent"
	platform "github.com/MalenkiySolovey/solovey-ui/internal/deployment"
	"github.com/MalenkiySolovey/solovey-ui/internal/zapretactivation"
	"github.com/MalenkiySolovey/solovey-ui/network/planner"
	"golang.org/x/sys/unix"
)

func TestZapretSocketWireIsOneRequestOneDescriptor(t *testing.T) {
	for _, tc := range []struct {
		name  string
		wire  []byte
		count int
		valid bool
	}{
		{"one", []byte{1}, 1, true},
		{"unknown byte", []byte{2}, 1, false},
		{"extra data", []byte{1, 1}, 1, false},
		{"no descriptor", []byte{1}, 0, false},
		{"two descriptors", []byte{1}, 2, false},
		{"truncated control", []byte{1}, 24, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Use a short directory so the generated path fits sockaddr_un.
			dir, err := os.MkdirTemp("/tmp", "sui-z-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(dir) })
			addr := &net.UnixAddr{Name: filepath.Join(dir, "socket"), Net: "unix"}
			listener, err := net.ListenUnix("unix", addr)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = listener.Close() })
			if err := preparePeerListener(listener); err != nil {
				t.Fatal(err)
			}
			client, err := net.DialUnix("unix", nil, addr)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			server, err := listener.AcceptUnix()
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			_ = server.SetReadDeadline(time.Now().Add(time.Second))
			socket, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, unix.IPPROTO_TCP)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(socket)
			var rights []byte
			if tc.count != 0 {
				fds := make([]int, tc.count)
				for i := range fds {
					fds[i] = socket
				}
				rights = unix.UnixRights(fds...)
			}
			if _, _, err := client.WriteMsgUnix(tc.wire, rights, nil); err != nil {
				t.Fatal(err)
			}
			writer, fd, err := readZapretSocket(server)
			if fd >= 0 {
				defer unix.Close(fd)
			}
			if !tc.valid {
				if err == nil || fd != -1 {
					t.Fatal("accepted an invalid wire request")
				}
				return
			}
			if err != nil || writer.PID != os.Getpid() || writer.UID != uint32(os.Geteuid()) || writer.GID != uint32(os.Getegid()) {
				t.Fatalf("writer was not taken from SCM_CREDENTIALS: %#v (%v)", writer, err)
			}
			if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil || flags&unix.FD_CLOEXEC == 0 {
				t.Fatalf("received descriptor was not close-on-exec: %x (%v)", flags, err)
			}
		})
	}
}

func TestZapretSocketScopeOnlyUnboundOwnedTCP(t *testing.T) {
	const ipv4 = unix.AF_INET
	open := func(kind int) int {
		t.Helper()
		fd, err := unix.Socket(ipv4, kind|unix.SOCK_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = unix.Close(fd) })
		return fd
	}
	tcp := open(unix.SOCK_STREAM)
	cookie, err := socketNetNSCookie(tcp)
	if err != nil {
		t.Fatal(err)
	}
	peer := PeerIdentity{UID: uint32(os.Geteuid()), GID: uint32(os.Getegid())}
	grant := ZapretSocketGrant{Scope: testZapretSocketScope(t, cookie, 2)}
	if err := grant.checkSocket(tcp, peer); err != nil {
		t.Fatalf("an unbound owner-created TCP socket was refused: %v", err)
	}
	wrongNamespace := ZapretSocketGrant{Scope: testZapretSocketScope(t, cookie+1, 2)}
	if err := wrongNamespace.checkSocket(tcp, peer); err == nil {
		t.Fatal("accepted another namespace cookie")
	}
	if err := grant.checkSocket(open(unix.SOCK_DGRAM), peer); err == nil {
		t.Fatal("accepted UDP outside the strategy's scope")
	}
	foreign := peer
	foreign.UID++
	if err := grant.checkSocket(tcp, foreign); err == nil {
		t.Fatal("accepted a socket owned by a different UID")
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := unix.Connect(tcp, &unix.SockaddrInet4{Port: listener.Addr().(*net.TCPAddr).Port, Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	if err := grant.checkSocket(tcp, peer); err == nil {
		t.Fatal("accepted a connected TCP socket")
	}
}

func TestZapretSocketNaiveGrantNarrowsTheStrategy(t *testing.T) {
	open := func(family, kind int) int {
		t.Helper()
		fd, err := unix.Socket(family, kind|unix.SOCK_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = unix.Close(fd) })
		return fd
	}
	tcp4, udp4, udp6 := open(unix.AF_INET, unix.SOCK_STREAM), open(unix.AF_INET, unix.SOCK_DGRAM), open(unix.AF_INET6, unix.SOCK_DGRAM)
	cookie, err := socketNetNSCookie(tcp4)
	if err != nil {
		t.Fatal(err)
	}
	revision := strings.Repeat("a", 64)
	egress := planner.ZapretEgress{NamespaceCookie: cookie, IfIndex: 2, RouteRevision: revision,
		IPv4Gateway: netip.MustParseAddr("192.0.2.1"), IPv6Gateway: netip.MustParseAddr("2001:db8::1")}
	request := zapretactivation.Request{OutboundRef: "naive", OutboundRevision: revision}
	facts := installedZapretFacts(request, &egress, nil, 1)
	ports := planner.ZapretPorts{TCP: []uint16{8443}, UDP: []uint16{8443}}
	facts.Zapret.SystemdFamilies = &planner.ZapretFamilies{IPv4: ports, IPv6: ports}
	plan, err := planner.CompileZapret(intent.ZapretPacketPathIntent{
		Schema: intent.ZapretPacketPathSchema, HostRef: hostref.Local(), Owner: intent.ZapretOwner,
		ResourceRef: "outbound:naive", OutboundRef: "naive", StrategyRef: "test", Purpose: intent.ZapretPurpose,
		StrategyRevision: revision, InputRevision: revision, DesiredRevision: revision,
		Protocols: []intent.PacketProtocol{intent.PacketProtocolTCP, intent.PacketProtocolUDP}, TCPPorts: ports.TCP, UDPPorts: ports.UDP,
		Directions: []intent.PacketDirection{intent.PacketDirectionOutbound},
	}, facts)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := plan.SocketScope()
	if err != nil {
		t.Fatal(err)
	}
	peer := PeerIdentity{UID: uint32(os.Geteuid()), GID: uint32(os.Getegid())}
	for _, tc := range []struct {
		name    string
		fd      int
		network zapretactivation.OuterNetwork
		want    bool
	}{
		{"H2 admits TCP4", tcp4, zapretactivation.OuterTCP, true},
		{"H2 rejects UDP4", udp4, zapretactivation.OuterTCP, false},
		{"H3 admits UDP4", udp4, zapretactivation.OuterUDP, true},
		{"H3 rejects TCP4", tcp4, zapretactivation.OuterUDP, false},
		{"H3 rejects the auxiliary UDP6 probe", udp6, zapretactivation.OuterUDP, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grant := ZapretSocketGrant{Scope: scope}
			if err := grant.checkSocket(tc.fd, peer); err != nil {
				t.Fatalf("fixture strategy should cover this unbound socket: %v", err)
			}
			grant.outer = zapretactivation.OuterSocket{Kind: "naive", Port: 8443, Family: zapretactivation.FamilyIPv4, Network: tc.network}
			if err := grant.checkSocket(tc.fd, peer); (err == nil) != tc.want {
				t.Fatalf("Naive socket admission = %v, want %t", err, tc.want)
			}
		})
	}
}

func TestZapretSocketAutoDetectInterface(t *testing.T) {
	const ifindex = 2
	revision := strings.Repeat("a", 64)
	request := zapretactivation.Request{OutboundRef: "direct-a", OutboundRevision: revision,
		Dial: zapretactivation.DialBinding{AutoDetectInterface: true}}
	egress := planner.ZapretEgress{NamespaceCookie: 11, IfIndex: ifindex,
		IPv4Gateway: netip.MustParseAddr("192.0.2.1"), RouteRevision: revision}
	ports := planner.ZapretPorts{TCP: []uint16{443}, UDP: []uint16{443}}
	facts := installedZapretFacts(request, &egress, nil, 1)
	facts.Zapret.SystemdFamilies = &planner.ZapretFamilies{IPv4: ports}
	plan, err := planner.CompileZapret(intent.ZapretPacketPathIntent{
		Schema: intent.ZapretPacketPathSchema, HostRef: hostref.Local(), Owner: intent.ZapretOwner,
		ResourceRef: "outbound:direct-a", OutboundRef: "direct-a", StrategyRef: "test", Purpose: intent.ZapretPurpose,
		StrategyRevision: revision, InputRevision: revision, DesiredRevision: revision,
		Protocols: []intent.PacketProtocol{intent.PacketProtocolTCP, intent.PacketProtocolUDP}, TCPPorts: ports.TCP, UDPPorts: ports.UDP,
		Directions: []intent.PacketDirection{intent.PacketDirectionOutbound},
	}, facts)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := plan.SocketScope()
	if err != nil {
		t.Fatal(err)
	}
	if !scope.AutoDetectInterface() {
		t.Fatal("compiled scope lost auto-detection")
	}
	for _, tc := range []struct {
		name             string
		protocol, device int
		valid            bool
	}{
		{"TCP detected", unix.IPPROTO_TCP, ifindex, true},
		{"TCP missing device", unix.IPPROTO_TCP, 0, false},
		{"TCP wrong device", unix.IPPROTO_TCP, ifindex + 1, false},
		{"UDP detected", unix.IPPROTO_UDP, ifindex, true},
		{"UDP first bind pending", unix.IPPROTO_UDP, 0, true},
		{"UDP wrong device", unix.IPPROTO_UDP, ifindex + 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := validZapretSocketInterface(scope, tc.device, tc.protocol); got != tc.valid {
				t.Fatalf("socket interface accepted = %v, want %v", got, tc.valid)
			}
		})
	}
}

func testZapretSocketScope(t *testing.T, cookie uint64, ifindex int32) planner.ZapretSocketScope {
	t.Helper()
	scope, err := testZapretSocketPlan(t, cookie, ifindex).SocketScope()
	if err != nil {
		t.Fatal(err)
	}
	return scope
}

func testZapretSocketPlan(t *testing.T, cookie uint64, ifindex int32) planner.ZapretPlan {
	t.Helper()
	revision := strings.Repeat("a", 64)
	plan, err := planner.CompileZapret(intent.ZapretPacketPathIntent{
		Schema: intent.ZapretPacketPathSchema, HostRef: hostref.Local(), Owner: intent.ZapretOwner,
		ResourceRef: "outbound:direct-a", OutboundRef: "direct-a", StrategyRef: "test", Purpose: intent.ZapretPurpose,
		StrategyRevision: revision, InputRevision: revision, DesiredRevision: revision,
		Protocols: []intent.PacketProtocol{intent.PacketProtocolTCP}, TCPPorts: []uint16{443},
		Directions: []intent.PacketDirection{intent.PacketDirectionOutbound},
	}, planner.Facts{
		HostRef: hostref.Local(), Revision: revision, CapabilityRevision: revision, InventoryComplete: true,
		Capability: platform.PlatformFact{Availability: platform.Available, Backend: planner.ZapretInstalledBackend},
		Zapret: &planner.ZapretFacts{
			OutboundRef: "direct-a", OutboundRevision: revision, Provider: "sing-box",
			DirectSocket: true, SocketMark: true, NFQueue: true, ConntrackAccounting: true, EgressGuard: true,
			InstalledEgress: &planner.ZapretEgress{NamespaceCookie: cookie, IfIndex: ifindex, IPv4Gateway: netip.MustParseAddr("192.0.2.1"), RouteRevision: revision},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}
