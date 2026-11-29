package outbounds

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-backend/storage/model"
	"github.com/MalenkiySolovey/solovey-ui/internal/zapretactivation"
)

func TestZapretRouteMarkInheritance(t *testing.T) {
	db := newFailoverDB(t)
	if err := db.AutoMigrate(&model.Setting{}); err != nil {
		t.Fatal(err)
	}
	base := model.Setting{Key: "config", Value: `{"route":{"default_mark":"0x4000_0000"}}`}
	if err := db.Create(&base).Error; err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, fields string
		want         uint32
	}{
		{"omitted", "", 0x40000000},
		{"explicit zero", `,"routing_mark":0`, 0x40000000},
		{"explicit override", `,"routing_mark":"0x80000000"`, 0x80000000},
	} {
		t.Run(test.name, func(t *testing.T) {
			row := model.Outbound{Tag: "a", Type: "direct", Options: json.RawMessage(`{"zapret":{"outboundRef":"a","enabled":true,"strategyRef":"proof"}` + test.fields + "}")}
			admitted, defaults, err := admitZapretRows(db, []*model.Outbound{&row}, func(input zapretactivation.Validation) ([]zapretactivation.Grant, error) {
				if len(input.Bindings) != 1 || input.Bindings[0].Dial.RoutingMark != test.want {
					t.Fatalf("unqualified effective mark: %+v", input.Bindings)
				}
				return []zapretactivation.Grant{{Request: input.Bindings[0], Generation: strings.Repeat("b", 64), StrategyRevision: strings.Repeat("c", 64)}}, nil
			})
			if err != nil || defaults.mark != 0x40000000 {
				t.Fatalf("route mark %#x: %v", defaults.mark, err)
			}
			before := string(row.Options)
			projected, err := projectZapretRuntime(row, false, defaults, admitted)
			if err != nil || strings.Contains(string(projected.Options), "routing_mark") || !strings.Contains(string(projected.Options), "protect_path") || string(row.Options) != before {
				t.Fatalf("invalid protected projection: %s, %v", projected.Options, err)
			}
			if _, err := projectZapretRuntime(row, false, zapretRouteDefaults{}, admitted); test.want == defaults.mark && !errors.Is(err, ErrZapretPacketPathUnqualified) {
				t.Fatalf("accepted a grant with a stale inherited mark: %v", err)
			}
		})
	}
}

func TestZapretRouteDefaultInterfaceInheritance(t *testing.T) {
	db := newFailoverDB(t)
	if err := db.AutoMigrate(&model.Setting{}); err != nil {
		t.Fatal(err)
	}
	const fixed = `"default_interface":"wan0","auto_detect_interface":true`
	const auto = `"auto_detect_interface":true`
	base := model.Setting{Key: "config", Value: `{}`}
	if err := db.Create(&base).Error; err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, route, fields, want string
		wantAuto                  bool
	}{
		{"fixed precedes auto", fixed, "", "wan0", false},
		{"null source permits fixed", fixed, `,"inet4_bind_address":null`, "wan0", false},
		{"explicit device overrides fixed", fixed, `,"bind_interface":"wan1"`, "wan1", false},
		{"explicit source overrides fixed", fixed, `,"inet4_bind_address":"192.0.2.4"`, "", false},
		{"auto", auto, "", "", true},
		{"null source permits auto", auto, `,"inet4_bind_address":null`, "", true},
		{"explicit device overrides auto", auto, `,"bind_interface":"wan1"`, "wan1", false},
		{"unspecified source overrides auto", auto, `,"inet6_bind_address":"::"`, "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := db.Model(&base).Update("value", `{"route":{`+test.route+`}}`).Error; err != nil {
				t.Fatal(err)
			}
			row := model.Outbound{Tag: "a", Type: "direct", Options: json.RawMessage(`{"zapret":{"outboundRef":"a","enabled":true,"strategyRef":"proof"}` + test.fields + "}")}
			admitted, defaults, err := admitZapretRows(db, []*model.Outbound{&row}, func(input zapretactivation.Validation) ([]zapretactivation.Grant, error) {
				if len(input.Bindings) != 1 || input.Bindings[0].Dial.Interface != test.want || input.Bindings[0].Dial.AutoDetectInterface != test.wantAuto {
					t.Fatalf("unexpected effective device: %+v", input.Bindings)
				}
				return []zapretactivation.Grant{{Request: input.Bindings[0], Generation: strings.Repeat("b", 64), StrategyRevision: strings.Repeat("c", 64)}}, nil
			})
			if err != nil || !defaults.autoDetectInterface {
				t.Fatalf("route interface %q: %v", defaults.bindInterface, err)
			}
			native, err := projectZapretRuntime(row, false, defaults, admitted)
			if err != nil {
				t.Fatal(err)
			}
			var saved, projected map[string]json.RawMessage
			if json.Unmarshal(row.Options, &saved) != nil || json.Unmarshal(native.Options, &projected) != nil ||
				string(saved["bind_interface"]) != string(projected["bind_interface"]) || !strings.Contains(string(native.Options), "protect_path") {
				t.Fatalf("unexpected runtime projection: %s", native.Options)
			}
			if test.wantAuto || test.want != "" && test.want == defaults.bindInterface {
				stale := defaults
				stale.bindInterface = "wan2"
				stale.autoDetectInterface = false
				if _, err := projectZapretRuntime(row, false, stale, admitted); !errors.Is(err, ErrZapretPacketPathUnqualified) {
					t.Fatalf("accepted a grant with a stale default interface: %v", err)
				}
			}
		})
	}
}
