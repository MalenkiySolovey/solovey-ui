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
			admitted, defaultMark, err := admitZapretRows(db, []*model.Outbound{&row}, func(input zapretactivation.Validation) ([]zapretactivation.Grant, error) {
				if len(input.Bindings) != 1 || input.Bindings[0].Dial.RoutingMark != test.want {
					t.Fatalf("unqualified effective mark: %+v", input.Bindings)
				}
				return []zapretactivation.Grant{{Request: input.Bindings[0], Generation: strings.Repeat("b", 64), StrategyRevision: strings.Repeat("c", 64)}}, nil
			})
			if err != nil || defaultMark != 0x40000000 {
				t.Fatalf("route mark %#x: %v", defaultMark, err)
			}
			before := string(row.Options)
			projected, err := projectZapretRuntime(row, false, defaultMark, admitted)
			if err != nil || strings.Contains(string(projected.Options), "routing_mark") || !strings.Contains(string(projected.Options), "protect_path") || string(row.Options) != before {
				t.Fatalf("invalid protected projection: %s, %v", projected.Options, err)
			}
			if _, err := projectZapretRuntime(row, false, 0, admitted); test.want == defaultMark && !errors.Is(err, ErrZapretPacketPathUnqualified) {
				t.Fatalf("accepted a grant with a stale inherited mark: %v", err)
			}
		})
	}
}
