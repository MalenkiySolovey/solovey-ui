//go:build shtorm_extended && with_quic

package service

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-backend/storage/model"
	dbsqlite "github.com/MalenkiySolovey/solovey-backend/storage/sqlite"
	entityoutbounds "github.com/MalenkiySolovey/solovey-ui/internal/entities/outbounds"
)

func TestMASQUEProfileDetourSurvivesProjectionAndGuardsTagMutations(t *testing.T) {
	initSettingTestDB(t)
	seedConfigBlobForHotReloadTest(t, json.RawMessage(`{"log":{"disabled":true},"outbounds":[{"type":"direct","tag":"direct"}]}`))
	svc, _, _ := newHotReloadConfigService(t)
	save := func(action, data string) error {
		_, err := svc.Save("outbounds", action, json.RawMessage(data), "", "admin", "fixture.invalid")
		return err
	}
	if err := save("new", `{"type":"direct","tag":"bootstrap"}`); err != nil {
		t.Fatal(err)
	}
	if err := save("new", `{"type":"masque","tag":"tunnel","detour":"direct","profile":{"detour":"bootstrap"},"use_l4_proxy":true}`); err != nil {
		t.Fatal(err)
	}
	db := dbsqlite.DB()
	var target model.Outbound
	if err := db.Where("tag = ?", "bootstrap").First(&target).Error; err != nil {
		t.Fatal(err)
	}
	renamed, err := json.Marshal(map[string]any{"id": target.Id, "type": "direct", "tag": "bootstrap-new"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ action, data string }{{"edit", string(renamed)}, {"del", `"bootstrap"`}} {
		if err := save(tc.action, tc.data); err == nil || !strings.Contains(err.Error(), "profile.detour") {
			t.Fatalf("%s error = %v, want profile.detour reference", tc.action, err)
		}
	}
	if err := save("new", `{"type":"masque","tag":"missing","profile":{"detour":"unknown"}}`); err == nil || !strings.Contains(err.Error(), "TRANSPORT_DETOUR_MISSING") {
		t.Fatalf("missing profile detour error = %v", err)
	}
	var count int64
	if err := db.Model(&model.Outbound{}).Where("tag IN ?", []string{"bootstrap-new", "missing"}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("rejected mutations persisted: count=%d err=%v", count, err)
	}
	config, err := svc.GetConfig("")
	if err != nil {
		t.Fatal(err)
	}
	var projected struct {
		Outbounds []struct {
			Tag     string `json:"tag"`
			Detour  string `json:"detour"`
			Profile struct {
				Detour string `json:"detour"`
			} `json:"profile"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal(*config, &projected); err != nil {
		t.Fatal(err)
	}
	for _, row := range projected.Outbounds {
		if row.Tag == "tunnel" && row.Detour == "direct" && row.Profile.Detour == "bootstrap" {
			return
		}
	}
	t.Fatal("runtime projection lost or conflated the relay and profile detours")
}

func TestMASQUEProfileCredentialsRetainTheirNestedOwner(t *testing.T) {
	initSettingTestDB(t)
	seedConfigBlobForHotReloadTest(t, json.RawMessage(`{"log":{"disabled":true},"outbounds":[{"type":"direct","tag":"direct"}]}`))
	svc, _, _ := newHotReloadConfigService(t)
	db := dbsqlite.DB()
	profile := map[string]any{"id": "fixture-device", "recreate": false}
	secrets := map[string]string{"auth_token": "private-masque-token-canary", "license_key": "private-masque-license-canary", "private_key": "private-masque-key-canary"}
	for field, value := range secrets {
		profile[field] = map[string]string{"intent": "replace", "value": value}
	}
	draft := map[string]any{"type": "masque", "tag": "owned-masque", "profile": profile, "use_l4_proxy": true, "tls": map[string]any{"server_name": "fixture.invalid"}}
	save := func(action string, value any) error {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		_, err = svc.Save("outbounds", action, raw, "", "admin", "fixture.invalid")
		return err
	}
	if err := save("new", draft); err != nil {
		t.Fatal(err)
	}
	var stored model.Outbound
	if err := db.Where("tag = ?", "owned-masque").First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	for _, value := range secrets {
		if bytes.Contains(stored.Options, []byte(value)) {
			t.Fatal("profile credential was stored as plaintext")
		}
	}
	view, err := entityoutbounds.GetAll(db)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(view)
	if bytes.Contains(encoded, []byte("canary")) || bytes.Contains(encoded, []byte("sbox:v1:")) {
		t.Fatal("normal read disclosed a profile credential")
	}
	var rows []map[string]any
	if json.Unmarshal(encoded, &rows) != nil {
		t.Fatal("invalid normal read")
	}
	var editable map[string]any
	for _, row := range rows {
		if row["tag"] == "owned-masque" {
			editable = row
		}
	}
	if editable == nil {
		t.Fatal("profile row missing")
	}
	nested := editable["profile"].(map[string]any)
	for field := range secrets {
		ref := nested[field].(map[string]any)
		if ref["present"] != true {
			t.Fatal("missing nested masked reference")
		}
		nested[field] = map[string]any{"intent": "unchanged", "reference": ref["reference"], "present": ref["present"], "rotationRevision": ref["rotationRevision"]}
	}
	nested["id"] = "edited-device"
	if err := save("edit", editable); err != nil {
		t.Fatal("masked nested edit rejected", err)
	}
	config, err := svc.GetConfig("")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range secrets {
		if !bytes.Contains(*config, []byte(value)) {
			t.Fatal("trusted projection lost profile credential")
		}
	}
	if !bytes.Contains(*config, []byte("edited-device")) || bytes.Contains(*config, []byte("sbox:v1:")) {
		t.Fatal("profile metadata or trusted projection changed")
	}
	if err := db.First(&stored, stored.Id).Error; err != nil {
		t.Fatal(err)
	}
	before := append([]byte(nil), stored.Options...)
	nested["AUTH_TOKEN"] = map[string]string{"intent": "replace", "value": "private-alias-canary"}
	if err := save("edit", editable); err == nil {
		t.Fatal("credential alias bypassed the nested owner")
	}
	if err := db.First(&stored, stored.Id).Error; err != nil || !bytes.Equal(before, stored.Options) {
		t.Fatal("rejected alias changed canonical profile")
	}
}
