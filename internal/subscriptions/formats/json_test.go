package formats

import (
	"encoding/json"
	"reflect"
	"testing"

	subcanonical "github.com/MalenkiySolovey/solovey-host/subscriptions/canonical"
	"github.com/MalenkiySolovey/solovey-ui/core/registry"
	"github.com/MalenkiySolovey/solovey-ui/internal/singbox/validation"
)

func TestJsonServiceAddFragmentToSupportedOutbounds(t *testing.T) {
	outbounds := []map[string]interface{}{
		{"type": "selector", "tag": "proxy"},
		{"type": "vless", "tag": "vless-out"},
		{"type": "vmess", "tag": "vmess-out"},
		{"type": "trojan", "tag": "trojan-out"},
		{"type": "shadowsocks", "tag": "ss-out"},
	}
	config := map[string]interface{}{
		"outbounds": &outbounds,
	}
	if err := ApplyJSONOptions(&config, JSONOptions{Fragment: `{"enabled":true,"packets":"tlshello"}`}); err != nil {
		t.Fatal(err)
	}

	for _, outbound := range outbounds {
		_, hasFragment := outbound["fragment"]
		switch outbound["type"] {
		case "vless", "vmess", "trojan":
			if !hasFragment {
				t.Fatalf("%s outbound is missing fragment: %#v", outbound["type"], outbound)
			}
		default:
			if hasFragment {
				t.Fatalf("%s outbound should not receive fragment: %#v", outbound["type"], outbound)
			}
		}
	}
}

func TestJsonServiceAddNoisesToSupportedOutbounds(t *testing.T) {
	outbounds := []map[string]interface{}{
		{"type": "selector", "tag": "proxy"},
		{"type": "vless", "tag": "vless-out"},
		{"type": "vmess", "tag": "vmess-out"},
		{"type": "trojan", "tag": "trojan-out"},
		{"type": "shadowsocks", "tag": "ss-out"},
	}
	config := map[string]interface{}{
		"outbounds": &outbounds,
	}
	if err := ApplyJSONOptions(&config, JSONOptions{Noises: `[{"type":"rand","packet":"tlshello"}]`}); err != nil {
		t.Fatal(err)
	}

	for _, outbound := range outbounds {
		_, hasNoises := outbound["noises"]
		switch outbound["type"] {
		case "vless", "vmess", "trojan":
			if !hasNoises {
				t.Fatalf("%s outbound is missing noises: %#v", outbound["type"], outbound)
			}
		default:
			if hasNoises {
				t.Fatalf("%s outbound should not receive noises: %#v", outbound["type"], outbound)
			}
		}
	}
}

func TestJsonServiceMuxToggle(t *testing.T) {
	outbounds := []map[string]interface{}{
		{"type": "vless", "tag": "vless-out"},
		{"type": "shadowsocks", "tag": "ss-out"},
	}
	config := map[string]interface{}{
		"outbounds": &outbounds,
	}
	if err := ApplyJSONOptions(&config, JSONOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, outbound := range outbounds {
		if _, ok := outbound["multiplex"]; ok {
			t.Fatalf("mux should be absent when subJsonMux=false: %#v", outbound)
		}
	}

	outbounds = []map[string]interface{}{
		{"type": "selector", "tag": "proxy"},
		{"type": "vless", "tag": "vless-out"},
		{"type": "vmess", "tag": "vmess-out"},
		{"type": "trojan", "tag": "trojan-out"},
		{"type": "shadowsocks", "tag": "ss-out"},
		{"type": "hysteria2", "tag": "hy2-out"},
	}
	config = map[string]interface{}{
		"outbounds": &outbounds,
	}
	if err := ApplyJSONOptions(&config, JSONOptions{Mux: true}); err != nil {
		t.Fatal(err)
	}

	for _, outbound := range outbounds {
		mux, hasMux := outbound["multiplex"]
		switch outbound["type"] {
		case "vless", "vmess", "trojan", "shadowsocks":
			if !hasMux {
				t.Fatalf("%s outbound is missing mux: %#v", outbound["type"], outbound)
			}
			muxMap, ok := mux.(map[string]interface{})
			if !ok || muxMap["enabled"] != true || muxMap["protocol"] != "smux" {
				t.Fatalf("unexpected mux settings for %s: %#v", outbound["type"], mux)
			}
		default:
			if hasMux {
				t.Fatalf("%s outbound should not receive mux: %#v", outbound["type"], outbound)
			}
		}
	}
}

func TestJsonServiceDirectRulesToggle(t *testing.T) {
	config := map[string]interface{}{}
	if err := ApplyJSONOptions(&config, JSONOptions{}); err != nil {
		t.Fatal(err)
	}
	route := config["route"].(map[string]interface{})
	if _, ok := route["rule_set"]; ok {
		t.Fatalf("direct rule_sets should be absent when subJsonDirectRules=false: %#v", route)
	}

	config = map[string]interface{}{}
	if err := ApplyJSONOptions(&config, JSONOptions{DirectRules: true}); err != nil {
		t.Fatal(err)
	}
	route = config["route"].(map[string]interface{})
	rules := route["rules"].([]interface{})
	if len(rules) < 2 {
		t.Fatalf("expected direct rule after sniff rule: %#v", rules)
	}
	directRule := rules[1].(map[string]interface{})
	if directRule["outbound"] != "direct" || directRule["action"] != "route" {
		t.Fatalf("unexpected direct rule: %#v", directRule)
	}
	ruleSetTags, ok := directRule["rule_set"].([]string)
	if !ok || len(ruleSetTags) != 2 || ruleSetTags[0] != "geosite-private" || ruleSetTags[1] != "geoip-private" {
		t.Fatalf("unexpected direct rule sets: %#v", directRule["rule_set"])
	}
	ruleSets := route["rule_set"].([]interface{})
	if !hasRuleSetTag(ruleSets, "geosite-private") || !hasRuleSetTag(ruleSets, "geoip-private") {
		t.Fatalf("private rule_sets missing: %#v", ruleSets)
	}
}

func TestRenderJSONAdaptsPanelFailoverToSelector(t *testing.T) {
	rendered, err := RenderJSON([]map[string]interface{}{
		{"type": "direct", "tag": "direct"},
		{
			"type":      "failover",
			"tag":       "remote-failover",
			"outbounds": []string{"node-a"},
			"failover": map[string]interface{}{
				"enabled":      true,
				"probe_target": "https://example.com/",
			},
		},
	}, JSONOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]interface{}
	if err := json.Unmarshal([]byte(rendered), &config); err != nil {
		t.Fatal(err)
	}
	outbounds, _ := config["outbounds"].([]interface{})
	group, _ := outbounds[1].(map[string]interface{})
	if group["type"] != "selector" || group["default"] != "node-a" {
		t.Fatalf("failover was not rendered as selector: %#v", group)
	}
	if _, leaked := group["failover"]; leaked {
		t.Fatalf("panel failover metadata leaked into client JSON: %#v", group)
	}
	members, _ := group["outbounds"].([]interface{})
	if len(members) != 2 || members[0] != "node-a" || members[1] != "direct" {
		t.Fatalf("selector members = %#v", group["outbounds"])
	}
}

func hasRuleSetTag(ruleSets []interface{}, tag string) bool {
	for _, ruleSet := range ruleSets {
		if got, ok := ruleSetTag(ruleSet); ok && got == tag {
			return true
		}
	}
	return false
}

func TestJSONRuntimeOutboundsStripsSubscriptionMetadataFromGroups(t *testing.T) {
	outbounds := []map[string]any{
		{"type": "direct", "tag": "direct"},
		{"type": "socks", "tag": "node-a", "server": "192.0.2.1", "server_port": 1080},
		{"type": "socks", "tag": "node-b", "server": "192.0.2.2", "server_port": 1081},
		{
			"type": "core-failover", "tag": "native-failover", "outbounds": []string{"node-b", "node-a"},
			"strategy": "cycle", "delay": "25ms",
		},
		{
			"type": "bond", "tag": "native-bond", "outbounds": []map[string]any{
				{"outbound": "node-b", "download_ratio": 35, "upload_ratio": 70},
				{"outbound": "node-a", "download_ratio": 65, "upload_ratio": 30},
			},
		},
		{
			"type": "failover", "tag": "proxy", "outbounds": []string{"node-a", "node-b"},
			"failover": map[string]any{"enabled": true, "probe_target": "https://example.com/"},
		},
	}
	for _, outbound := range outbounds {
		outbound[subcanonical.MetadataKey] = map[string]any{"source_format": subcanonical.FormatSingBox}
	}
	before, err := json.Marshal(outbounds)
	if err != nil {
		t.Fatal(err)
	}

	var want []map[string]any
	if err := json.Unmarshal([]byte(`[
		{"type":"direct","tag":"direct"},
		{"type":"socks","tag":"node-a","server":"192.0.2.1","server_port":1080},
		{"type":"socks","tag":"node-b","server":"192.0.2.2","server_port":1081},
		{"type":"failover","tag":"native-failover","strategy":"cycle","delay":"25ms","outbounds":[
			{"type":"selector","default":"node-b","outbounds":["node-b"]},
			{"type":"selector","default":"node-a","outbounds":["node-a"]}
		]},
		{"type":"bond","tag":"native-bond","outbounds":[
			{"outbound":{"type":"selector","default":"node-b","outbounds":["node-b"]},"download_ratio":35,"upload_ratio":70},
			{"outbound":{"type":"selector","default":"node-a","outbounds":["node-a"]},"download_ratio":65,"upload_ratio":30}
		]},
		{"type":"selector","tag":"proxy","default":"node-a","outbounds":["node-a","node-b","direct"]}
	]`), &want); err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, got []map[string]any) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("rendered %d outbounds, want %d", len(got), len(want))
		}
		for i, outbound := range got {
			if _, exists := outbound[subcanonical.MetadataKey]; exists {
				t.Errorf("outbound %q still contains %s", outbound["tag"], subcanonical.MetadataKey)
				continue
			}
			if !reflect.DeepEqual(outbound, want[i]) {
				t.Errorf("outbound %d = %#v, want %#v", i, outbound, want[i])
			}
		}
	}

	t.Run("runtime-outbounds", func(t *testing.T) {
		rendered, err := jsonRuntimeOutbounds(outbounds)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(rendered)
		if err != nil {
			t.Fatal(err)
		}
		var got []map[string]any
		if err := json.Unmarshal(encoded, &got); err != nil {
			t.Fatal(err)
		}
		check(t, got)
	})
	t.Run("client-json", func(t *testing.T) {
		rendered, err := RenderJSON(outbounds, JSONOptions{})
		if !registry.Resolve("outbounds", "failover").Available() || !registry.Resolve("outbounds", "bond").Available() {
			if err == nil || rendered != "" {
				t.Fatal("client JSON accepted native groups without provider support")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		var config struct {
			Outbounds []map[string]any `json:"outbounds"`
		}
		if err := json.Unmarshal([]byte(rendered), &config); err != nil {
			t.Fatal(err)
		}
		check(t, config.Outbounds)
		if err := validation.ValidateConfig([]byte(rendered)); err != nil {
			t.Fatal(err)
		}
	})

	after, err := json.Marshal(outbounds)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("rendering mutated the original outbound model")
	}
}
