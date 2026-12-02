//go:build linux && !minimal

package privilegedbroker

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-ui/internal/zapretactivation"
	"github.com/google/nftables"
)

func TestInstalledZapretProcdRegistersOnlyUnderProcdAuthority(t *testing.T) {
	client := procdManifestClientFixture()
	client.CgroupPolicy = CgroupOptional
	client.CgroupAuthorityRevision = CgroupAuthorityRevisionV1
	manifest, err := FinalizeManifest(Manifest{Schema: ManifestSchemaProcd, ApplicationOwnerRevision: strings.Repeat("1", 64), Clients: []ClientManifest{client}})
	if err != nil {
		t.Fatal(err)
	}
	resolve := func([]json.RawMessage, []zapretactivation.Request, map[string]json.RawMessage, func(int, int) error) (InstalledZapretStrategies, error) {
		t.Fatal("registration must not resolve strategy inputs")
		return InstalledZapretStrategies{}, nil
	}
	for _, tt := range []struct {
		name     string
		manifest Manifest
		denyPort uint32
		want     bool
	}{
		{name: "procd file journal", manifest: manifest, want: true},
		{name: "systemd manifest", manifest: Manifest{Schema: ManifestSchemaSystemd}},
		{name: "inherited systemd owner", manifest: manifest, denyPort: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reg := NewRegistry()
			server := &Server{Registry: reg, Journal: &FileJournal{}, Attestor: ManifestAttestor{Manifest: tt.manifest}}
			err := RegisterInstalledZapret(t.Context(), server, StandaloneOwned, &ListenerSet{deny: zapretDenyIdentity{port: tt.denyPort}}, resolve)
			if (err == nil) != tt.want {
				t.Fatalf("registration error: %v", err)
			}
			want := []Verb{VerbZapretAcquire, VerbZapretObserve, VerbZapretRelease, VerbZapretValidate}
			slices.Sort(want)
			got := reg.Verbs(RolePanel)
			slices.Sort(got)
			if tt.want && !slices.Equal(got, want) || !tt.want && len(got) != 0 {
				t.Fatalf("Panel operations = %v, admitted = %t", got, tt.want)
			}
			if got := reg.Verbs(RoleSSHProof); len(got) != 0 {
				t.Fatalf("SSH proof client received Zapret operations: %v", got)
			}
		})
	}
}

func TestInstalledZapretProcdRequiresCurrentPanelMainPID(t *testing.T) {
	layout, _ := zapretInstallationLayout(StandaloneOwned)
	owner := installedZapret{layout: layout}
	peer := PeerIdentity{UID: 1001, hasLiveness: true, Supervisor: "procd", CgroupPolicy: CgroupOptional,
		ManifestClient: "panel", SupervisorRelation: ProcdRelationMain, PID: 101, SupervisorPID: 101, StartTime: "99", SupervisorStart: "99"}
	if !zapretPanelPeer(peer, true) || zapretPanelPeer(peer, false) {
		t.Fatal("the attested procd main process has the wrong authority")
	}
	batch := strings.Repeat("a", 64)
	payload, err := json.Marshal(zapretactivation.Retirement{BatchID: batch})
	if err != nil {
		t.Fatal(err)
	}
	call := Request{Payload: payload}
	for name, change := range map[string]func(*PeerIdentity){
		"root":         func(p *PeerIdentity) { p.UID = 0 },
		"readiness":    func(p *PeerIdentity) { p.CapabilitiesOnly = true },
		"other client": func(p *PeerIdentity) { p.ManifestClient = "ssh-proof" },
		"wrong PID":    func(p *PeerIdentity) { p.SupervisorPID++ },
		"reused PID":   func(p *PeerIdentity) { p.SupervisorStart = "44" },
		"no pidfd":     func(p *PeerIdentity) { p.hasLiveness = false },
		"descendant":   func(p *PeerIdentity) { p.SupervisorRelation = ProcdRelationAncestor },
	} {
		t.Run(name, func(t *testing.T) {
			other := peer
			change(&other)
			if zapretPanelPeer(other, true) {
				t.Fatal("unexpected procd Zapret peer authority")
			}
			if _, err := owner.observe(t.Context(), call, other); publicCode(err) != CodeValidation {
				t.Fatalf("observation was not rejected before accessing state: %v", err)
			}
			if _, err := owner.retire(t.Context(), call, other); publicCode(err) != CodeValidation {
				t.Fatalf("retirement was not rejected before accessing state: %v", err)
			}
		})
	}
}

func TestInstalledZapretDoesNotTrustFirewallTableName(t *testing.T) {
	for name, hook := range map[string]*nftables.ChainHook{
		"output": nftables.ChainHookOutput, "mangle_postrouting": nftables.ChainHookPostrouting,
	} {
		chain := &nftables.Chain{Table: &nftables.Table{Name: "fw4", Family: nftables.TableFamilyINet},
			Name: name, Hooknum: hook, Priority: nftables.ChainPriorityFilter}
		if err := checkZapretHookInventory(t.Context(), []*nftables.Chain{chain}, nil, false, false, false, nil); !errors.Is(err, errZapretForeignHooks) {
			t.Errorf("unqualified fw4 %s hook was not refused: %v", name, err)
		}
	}
}
