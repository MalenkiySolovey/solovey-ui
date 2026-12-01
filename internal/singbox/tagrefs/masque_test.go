package tagrefs

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-backend/storage/model"
	"github.com/MalenkiySolovey/solovey-ui/core/registry"
)

func TestMASQUEProfileDetourReferenceIsDistinctFromRelay(t *testing.T) {
	rows := []model.Outbound{
		{Id: 1, Type: "masque", Tag: "tunnel", Options: json.RawMessage(`{"detour":"relay","profile":{"detour":"bootstrap"}}`)},
		{Id: 2, Type: "socks", Tag: "unrelated", Options: json.RawMessage(`{"profile":{"detour":"bootstrap"}}`)},
	}
	bootstrap := scanOutboundRowsForTag(rows, "bootstrap", 0)
	if len(bootstrap) != 1 || bootstrap[0].Locator != `outbound "tunnel" (profile.detour)` || bootstrap[0].Lazy {
		t.Fatalf("profile references = %+v", bootstrap)
	}
	relay := scanOutboundRowsForTag(rows, "relay", 0)
	if len(relay) != 1 || relay[0].Locator != `outbound "tunnel" (detour)` {
		t.Fatalf("relay references = %+v", relay)
	}
	if refs := scanOutboundRowsForTag(rows, "bootstrap", 1); len(refs) != 0 {
		t.Fatalf("excluded owner leaked references: %+v", refs)
	}
}

func TestMASQUEProfileDetourUsesExistingDependencyGraph(t *testing.T) {
	masque := func(options string) model.Outbound {
		return model.Outbound{Type: "masque", Tag: "tunnel", Options: json.RawMessage(options)}
	}
	for _, tc := range []struct {
		name      string
		rows      []model.Outbound
		endpoints []model.Endpoint
		wantErr   string
	}{
		{name: "default", rows: []model.Outbound{masque(`{"detour":"relay","profile":{}}`), {Type: "direct", Tag: "relay"}}},
		{name: "separate outbound", rows: []model.Outbound{masque(`{"detour":"relay","profile":{"detour":"bootstrap"}}`), {Type: "direct", Tag: "relay"}, {Type: "direct", Tag: "bootstrap"}}},
		{name: "endpoint", rows: []model.Outbound{masque(`{"profile":{"detour":"bootstrap"}}`)}, endpoints: []model.Endpoint{{Type: "wireguard", Tag: "bootstrap"}}},
		{name: "missing", rows: []model.Outbound{masque(`{"profile":{"detour":"unknown"}}`)}, wantErr: "TRANSPORT_DETOUR_MISSING"},
		{name: "self", rows: []model.Outbound{masque(`{"profile":{"detour":"tunnel"}}`)}, wantErr: "TRANSPORT_DETOUR_CYCLE"},
		{name: "via group", rows: []model.Outbound{masque(`{"profile":{"detour":"bootstrap"}}`), {Type: "selector", Tag: "bootstrap", Options: json.RawMessage(`{"outbounds":["tunnel"]}`)}}, wantErr: "TRANSPORT_DETOUR_CYCLE"},
		{name: "via endpoint", rows: []model.Outbound{masque(`{"profile":{"detour":"bootstrap"}}`)}, endpoints: []model.Endpoint{{Type: "wireguard", Tag: "bootstrap", Options: json.RawMessage(`{"detour":"tunnel"}`)}}, wantErr: "TRANSPORT_DETOUR_CYCLE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantErr := tc.wantErr
			if !registry.Resolve("outbounds", "masque").Available() {
				wantErr = "" // unavailable history does not participate in runtime validation
			}
			err := ValidateTransportDownloadReferences(tc.rows, tc.endpoints)
			if wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.HasPrefix(err.Error(), wantErr+":") {
				t.Fatalf("validation error = %v, want %s", err, wantErr)
			}
		})
	}
}
