//go:build linux && !minimal

package privilegedbroker

import (
	"errors"
	"testing"

	"github.com/MalenkiySolovey/solovey-ui/network/planner"
	"github.com/google/nftables"
)

func TestInstalledZapretFW4Inventory(t *testing.T) {
	table := &nftables.Table{Family: nftables.TableFamilyINet, Name: "fw4"}
	marker := &nftables.Chain{Table: table, Name: zapretFW4Mark}
	input := &nftables.Chain{Table: table, Name: "input", Type: nftables.ChainTypeFilter,
		Hooknum: nftables.ChainHookInput, Priority: nftables.ChainPriorityRef(0)}
	output := &nftables.Chain{Table: table, Name: "output", Type: nftables.ChainTypeFilter,
		Hooknum: nftables.ChainHookOutput, Priority: nftables.ChainPriorityRef(0)}
	mangle := &nftables.Chain{Table: table, Name: "mangle_output", Type: nftables.ChainTypeRoute,
		Hooknum: nftables.ChainHookOutput, Priority: nftables.ChainPriorityRef(-150)}
	unknown := &nftables.Chain{Table: table, Name: "earlier_mark", Type: nftables.ChainTypeFilter,
		Hooknum: nftables.ChainHookOutput, Priority: nftables.ChainPriorityRef(-301)}
	wrong := *output
	wrong.Priority = nftables.ChainPriorityRef(10)
	sameName := *output
	sameName.Table = &nftables.Table{Family: nftables.TableFamilyIPv4, Name: "fw4"}
	approved := []*nftables.Chain{marker, input, output, mangle}
	if err := checkZapretHookInventory(t.Context(), approved, nil, true, false, true, nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		chains []*nftables.Chain
		fw4    bool
		tun    *planner.ZapretTUNScope
	}{
		{"no overlay attestation", approved, false, nil},
		{"no applied marker", approved[1:], true, nil},
		{"wrong priority", []*nftables.Chain{marker, input, &wrong}, true, nil},
		{"extra fw4 base hook", append(append([]*nftables.Chain(nil), approved...), unknown), true, nil},
		{"independent output hook", append(append([]*nftables.Chain(nil), approved...), &sameName), true, nil},
		{"TUN refused", approved, true, &planner.ZapretTUNScope{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkZapretHookInventory(t.Context(), tc.chains, tc.tun, false, false, tc.fw4, nil); !errors.Is(err, errZapretForeignHooks) {
				t.Fatalf("got %v, want foreign hook refusal", err)
			}
		})
	}
}
