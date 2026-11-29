//go:build linux && !minimal

package privilegedbroker

import (
	"net"
	"net/netip"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-ui/network/planner"
	route "github.com/sagernet/netlink"
	"golang.org/x/sys/unix"
)

func TestZapretTUNReservationIdentity(t *testing.T) {
	revision := strings.Repeat("a", 64)
	link := &route.Tuntap{
		LinkAttrs:  route.LinkAttrs{Name: planner.ZapretTUNName, Index: 17, Alias: zapretTUNAliasPrefix + revision},
		Mode:       route.TUNTAP_MODE_TUN,
		NonPersist: true,
	}
	for _, test := range []struct {
		name     string
		active   string
		retained bool
		want     int
	}{
		{name: "active generation", active: revision, want: 17},
		{name: "retained owner verification available", retained: true, want: 17},
		{name: "alias alone"},
		{name: "different active generation", active: strings.Repeat("b", 64), retained: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := zapretTUNReservationIndex(link, test.active, test.retained); got != test.want {
				t.Fatalf("reservation index=%d, want %d", got, test.want)
			}
		})
	}
	for _, change := range []func(*route.Tuntap){
		func(v *route.Tuntap) { v.Name = "other" },
		func(v *route.Tuntap) { v.Alias = "other:" + revision },
		func(v *route.Tuntap) { v.NonPersist = false },
		func(v *route.Tuntap) { v.Mode = route.TUNTAP_MODE_TAP },
	} {
		foreign := *link
		change(&foreign)
		if got := zapretTUNReservationIndex(&foreign, "", true); got != 0 {
			t.Fatalf("foreign reservation index=%d", got)
		}
	}
}

func TestZapretTUNPeerReservationIsExactlyOnLink(t *testing.T) {
	for _, ip := range []string{"192.0.2.2", "fd71:5::2"} {
		t.Run(ip, func(t *testing.T) {
			peer := netip.MustParseAddr(ip)
			wanted := route.Route{
				LinkIndex: 17, Scope: route.SCOPE_LINK, Protocol: unix.RTPROT_STATIC,
				Table: unix.RT_TABLE_MAIN, Type: unix.RTN_UNICAST,
				Dst: &net.IPNet{IP: peer.AsSlice(), Mask: net.CIDRMask(peer.BitLen(), peer.BitLen())},
			}
			if peer.Is6() {
				wanted.Scope = route.SCOPE_UNIVERSE
			}
			if !exactZapretTUNPeerRoute(wanted, peer, 17) {
				t.Fatal("did not recognize the broker's on-link host route")
			}
			for _, change := range []func(*route.Route){
				func(v *route.Route) { v.LinkIndex = 18 },
				func(v *route.Route) { v.Protocol = unix.RTPROT_BOOT },
				func(v *route.Route) { v.Gw = net.ParseIP(ip) },
				func(v *route.Route) {
					v.Dst = &net.IPNet{IP: peer.AsSlice(), Mask: net.CIDRMask(peer.BitLen()-1, peer.BitLen())}
				},
			} {
				foreign := wanted
				change(&foreign)
				if exactZapretTUNPeerRoute(foreign, peer, 17) {
					t.Fatalf("accepted a foreign route: %v", foreign)
				}
			}
		})
	}
}
