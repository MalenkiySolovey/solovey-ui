//go:build linux && !minimal

package planner

import (
	"net/netip"
	"testing"

	"github.com/mdlayher/netlink"
	"golang.org/x/sys/unix"
)

func TestZapretTUNIPv6Policy(t *testing.T) {
	scope := ZapretTUNScope{
		Ingress: "ingress0", Client: netip.MustParseAddr("fd71:1::2"),
		Destination: netip.MustParsePrefix("fd71:2::/65"), Table: 47000, Priority: 11001,
	}
	if !scope.valid() {
		t.Fatalf("IPv6 scope rejected: %+v", scope)
	}
	mixed := scope
	mixed.Client = netip.MustParseAddr("192.0.2.2")
	if mixed.valid() {
		t.Fatal("mixed ingress and destination families accepted")
	}
	build := func(priority, table uint32, action byte) []byte {
		t.Helper()
		attrs := netlink.NewAttributeEncoder()
		attrs.Uint32(unix.FRA_PRIORITY, priority)
		attrs.Uint32(unix.FRA_TABLE, table)
		attrs.String(unix.FRA_IIFNAME, scope.Ingress)
		attrs.Bytes(unix.FRA_SRC, scope.Client.AsSlice())
		attrs.Bytes(unix.FRA_DST, scope.Destination.Addr().AsSlice())
		encoded, err := attrs.Encode()
		if err != nil {
			t.Fatal(err)
		}
		return append([]byte{unix.AF_INET6, 65, 128, 0, 0, 0, 0, action, 0, 0, 0, 0}, encoded...)
	}
	lookup := build(scope.Priority, scope.Table, unix.FR_ACT_TO_TBL)
	prohibit := build(scope.Priority+1, 0, unix.FR_ACT_PROHIBIT)
	for _, example := range []struct {
		row  []byte
		mask uint8
	}{{lookup, 2}, {prohibit, 4}} {
		if mask, err := classifyTUNPolicy(example.row, scope); mask != example.mask || err != nil {
			t.Fatalf("policy classified as (%d, %v), want mask %d", mask, err, example.mask)
		}
	}
	lookup[2] = 64
	if _, err := classifyTUNPolicy(lookup, scope); err == nil {
		t.Fatal("lookup for a shared IPv6 source prefix accepted")
	}
	if _, err := classifyTUNPolicy(build(scope.Priority+2, scope.Table, unix.FR_ACT_TO_TBL), scope); err == nil {
		t.Fatal("other lookup of the reserved IPv6 table accepted")
	}
}
