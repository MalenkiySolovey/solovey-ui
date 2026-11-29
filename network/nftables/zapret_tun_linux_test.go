//go:build linux && !minimal

package nftables

import (
	"net/netip"
	"testing"

	"github.com/MalenkiySolovey/solovey-ui/network/planner"
	"golang.org/x/sys/unix"
)

func TestZapretTUNEstablishedInputRequiresLiveApproval(t *testing.T) {
	scope := planner.ZapretTUNScope{
		Ingress: "outside", Client: netip.MustParseAddr("fd71:4::2"),
		Destination: netip.MustParsePrefix("2001:db8::2/128"), LocalTCP: netip.MustParseAddr("fd71:5::1"),
	}
	retained, err := newZapretBatch(planner.ZapretDenyTable, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := retained.addZapretTUNDeny(scope); err != nil {
		t.Fatal(err)
	}
	for _, message := range retained.finish() {
		if message.Header.Type != zapretNFTType(unix.NFT_MSG_NEWRULE) {
			continue
		}
		chain, fields := zapretReplyRuleExpressions(t, message)
		if (chain == zapretTUNInputName || chain == zapretTUNPrecheckName) && (fields["ct"] || fields["socket"]) {
			t.Fatalf("retained INPUT hook %s can accept on connection evidence alone", chain)
		}
	}
	live, err := newZapretBatch(planner.ZapretInstalledTable, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := live.addZapretTUNLocalApproval(&planner.ZapretTUNForward{Scope: scope, DeviceIfIndex: 17}); err != nil {
		t.Fatal(err)
	}
	var socketApproval, establishedApproval int
	for _, message := range live.finish() {
		if message.Header.Type != zapretNFTType(unix.NFT_MSG_NEWRULE) {
			continue
		}
		_, fields := zapretReplyRuleExpressions(t, message)
		if fields["socket"] {
			socketApproval++
		}
		if fields["ct"] && fields["payload"] && fields["meta"] {
			establishedApproval++
		}
	}
	if socketApproval != 1 || establishedApproval != 1 {
		t.Fatalf("wanted separate socket and scoped established approvals, got %d/%d", socketApproval, establishedApproval)
	}
}
