package outbounds

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-backend/storage/model"
	"github.com/MalenkiySolovey/solovey-host/network/intent"
	"github.com/MalenkiySolovey/solovey-ui/core/registry"
	"github.com/MalenkiySolovey/solovey-ui/internal/zapretactivation"
	C "github.com/sagernet/sing-box/constant"
)

func TestZapretSnellSaveKeepsBindingOutsideNativeSchema(t *testing.T) {
	for _, tc := range []struct {
		name, attachment, extra, wantError string
		quiesce                            bool
	}{
		{"off", `{"outboundRef":"snell-proxy","enabled":false,"strategyRef":"proof"}`, `,"detour":"underlay"`, "", false},
		{"on", `{"outboundRef":"snell-proxy","enabled":true,"strategyRef":"proof"}`, "", "", true},
		{"bad-native", `{"outboundRef":"snell-proxy","enabled":true,"strategyRef":"proof"}`, `,"obfs_mode":"http"`, "SNELL_OPTIONS_INVALID", false},
		{"bad-binding", `{"outboundRef":"other","enabled":true,"strategyRef":"proof"}`, "", "binding identity does not match the outbound", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newFailoverDB(t)
			if err := db.AutoMigrate(&model.Endpoint{}, &model.Service{}, &model.Setting{}); err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&model.Outbound{Tag: "underlay", Type: "direct", Options: json.RawMessage(`{}`)}).Error; err != nil {
				t.Fatal(err)
			}
			data := json.RawMessage(`{"type":"snell","tag":"snell-proxy","version":6,"psk":"fixture-psk-12","server":"203.0.113.2","server_port":19083,"zapret":` + tc.attachment + tc.extra + `}`)
			if tc.quiesce {
				if _, err := Save(db, "new", data); !errors.Is(err, ErrZapretPacketPathUnqualified) {
					t.Fatalf("unqualified save accepted or wrong error: %v", err)
				}
			}
			change, err := SaveForCoreLifecycle(db, "new", data)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("expected %s, got %v", tc.wantError, err)
				}
				return
			}
			if err != nil || change.QuiesceCore != tc.quiesce {
				t.Fatalf("change = %+v, err = %v", change, err)
			}
			var saved model.Outbound
			if err := db.Where("tag = ?", "snell-proxy").First(&saved).Error; err != nil {
				t.Fatal(err)
			}
			fields, binding, err := zapretOptions(saved)
			if err != nil || binding == nil || binding.Enabled != tc.quiesce || binding.StrategyRef != "proof" {
				t.Fatalf("stored binding = %+v, err = %v", binding, err)
			}
			if !tc.quiesce && string(fields["detour"]) != `"underlay"` {
				t.Fatalf("OFF lost the native detour: %s", fields["detour"])
			}
		})
	}
}

func TestZapretOuterSocketProjection(t *testing.T) {
	domainTCP := func(kind string) zapretactivation.OuterSocket {
		return zapretactivation.OuterSocket{Kind: kind, Port: 443, Network: zapretactivation.OuterTCP}
	}
	for _, tc := range []struct {
		name, kind, fields string
		want               zapretactivation.OuterSocket
		deny               string
	}{
		{"trusttunnel-http2", "trusttunnel", `"server":"proxy.example","server_port":443,"network":"udp","multiplex":{"enabled":true}`, domainTCP("trusttunnel"), ""},
		{"trusttunnel-http3", "trusttunnel", `"server":"2001:db8::2","server_port":443,"quic":true,"network":"tcp"`, zapretactivation.OuterSocket{Kind: "trusttunnel", Port: 443, Family: zapretactivation.FamilyIPv6, Network: zapretactivation.OuterUDP}, ""},
		{"trusttunnel-invalid-quic", "trusttunnel", `"server":"proxy.example","server_port":443,"quic":"on"`, zapretactivation.OuterSocket{}, "invalid TrustTunnel endpoint or QUIC option"},
		{"mieru-tcp", "mieru", `"server":"proxy.example","server_port":443,"transport":"TCP"`, domainTCP("mieru"), ""},
		{"mieru-udp-union", "mieru", `"server":"198.18.0.2","server_port":443,"server_ports":["444-447","446-448","00100-00101"],"transport":"UDP"`, zapretactivation.OuterSocket{Kind: "mieru", Family: zapretactivation.FamilyIPv4, Network: zapretactivation.OuterUDP,
			PortRanges: []intent.PortInterval{{First: 100, Last: 101}, {First: 443, Last: 448}}}, ""},
		{"mieru-tcp-range", "mieru", `"server":"2001:db8::2","server_ports":"443-444","transport":"TCP"`, zapretactivation.OuterSocket{Kind: "mieru", Family: zapretactivation.FamilyIPv6, Network: zapretactivation.OuterTCP,
			PortRanges: []intent.PortInterval{{First: 443, Last: 444}}}, ""},
		{"mieru-no-transport", "mieru", `"server":"proxy.example","server_port":443`, zapretactivation.OuterSocket{}, "transport must be TCP or UDP"},
		{"mieru-invalid-range", "mieru", `"server":"proxy.example","server_ports":["0-65535"],"transport":"TCP"`, zapretactivation.OuterSocket{}, "Mieru server_ports entry 1"},
		{"mieru-invalid-suffix", "mieru", `"server":"proxy.example","server_ports":"443-444x","transport":"UDP"`, zapretactivation.OuterSocket{}, "Mieru server_ports entry 1"},
		{"sudoku-masked", "sudoku", `"server":"proxy.example","server_port":443,"http_mask":{"enabled":true,"mode":"ws","host":"other.example"}`, domainTCP("sudoku"), ""},
		{"sudoku-off-endpoint", "sudoku", `"server":"127.0.0.1","server_port":443`, zapretactivation.OuterSocket{}, "admitted egress"},
		{"http-ipv4", "http", `"server":"198.18.0.2","server_port":3128`, zapretactivation.OuterSocket{Kind: "http", Port: 3128, Family: zapretactivation.FamilyIPv4}, ""},
		{"http-hostname", "http", `"server":"proxy.example","server_port":443`, zapretactivation.OuterSocket{Kind: "http", Port: 443}, ""},
		{"http-detour", "http", `"server":"198.18.0.2","server_port":3128,"detour":"group"`, zapretactivation.OuterSocket{}, "owns egress selection"},
		{"http-detour-alias", "http", `"server":"198.18.0.2","server_port":3128,"Detour":"other"`, zapretactivation.OuterSocket{}, "ZAPRET_BINDING_INVALID"},
		{"http-no-port", "http", `"server":"198.18.0.2"`, zapretactivation.OuterSocket{}, "explicit outer port"},
		{"http-loopback", "http", `"server":"127.0.0.1","server_port":3128`, zapretactivation.OuterSocket{}, "admitted egress"},
		{"naive-h2", "naive", `"server":"198.18.0.2","server_port":8443`, zapretactivation.OuterSocket{Kind: "naive", Port: 8443, Family: zapretactivation.FamilyIPv4, Network: zapretactivation.OuterTCP}, ""},
		{"naive-h3", "naive", `"server":"198.18.0.2","server_port":8443,"quic":true`, zapretactivation.OuterSocket{Kind: "naive", Port: 8443, Family: zapretactivation.FamilyIPv4, Network: zapretactivation.OuterUDP}, ""},
		{"naive-detoured", "naive", `"server":"198.18.0.2","server_port":8443,"detour":"underlay"`, zapretactivation.OuterSocket{}, "owns egress selection"},
		{"snell-v4", "snell", `"server":"proxy.example","server_port":443,"version":4`, zapretactivation.OuterSocket{Kind: "snell", Port: 443}, ""},
		{"snell-v6-logical-udp", "snell", `"server":"2001:db8::2","server_port":443,"version":6,"network":"udp"`, zapretactivation.OuterSocket{Kind: "snell", Port: 443, Family: zapretactivation.FamilyIPv6}, ""},
		{"snell-detoured", "snell", `"server":"proxy.example","server_port":443,"detour":"underlay"`, zapretactivation.OuterSocket{}, "owns egress selection"},
		{"group", "selector", `"outbounds":["member"]`, zapretactivation.OuterSocket{}, "no shared dial path"},
		{"hysteria-v1-fixed", "hysteria", `"server":"198.18.0.2","server_port":443,"obfs":"fixture","network":"tcp"`, zapretactivation.OuterSocket{Kind: "hysteria", Port: 443, Family: zapretactivation.FamilyIPv4}, ""},
		{"hysteria-v1-hops", "hysteria", `"server":"proxy.example","server_ports":"443:444"`, zapretactivation.OuterSocket{Kind: "hysteria",
			PortRanges: []intent.PortInterval{{First: 443, Last: 444}}}, ""},
		{"hysteria-v1-no-port", "hysteria", `"server":"proxy.example","server_ports":["444:443"]`, zapretactivation.OuterSocket{}, "explicit outer port"},
		{"hysteria-ipv6", "hysteria2", `"server":"2001:db8::2","server_port":443`, zapretactivation.OuterSocket{Kind: "hysteria2", Port: 443, Family: zapretactivation.FamilyIPv6}, ""},
		{"hysteria-realm", "hysteria2", `"realm":{}`, zapretactivation.OuterSocket{}, "dynamic peer sockets"},
		{"hysteria-hop", "hysteria2", `"server":"198.18.0.2","server_ports":["444:445","443:444","65535:"]`, zapretactivation.OuterSocket{Kind: "hysteria2", Family: zapretactivation.FamilyIPv4,
			PortRanges: []intent.PortInterval{{First: 443, Last: 445}, {First: 65535, Last: 65535}}}, ""},
		{"hysteria-hop-overrides-fixed", "hysteria2", `"server":"proxy.example","server_port":80,"server_ports":"443:444"`, zapretactivation.OuterSocket{Kind: "hysteria2",
			PortRanges: []intent.PortInterval{{First: 443, Last: 444}}}, ""},
		{"hysteria-hop-empty", "hysteria2", `"server":"198.18.0.2","server_port":443,"server_ports":["444:443"]`, zapretactivation.OuterSocket{Kind: "hysteria2", Port: 443, Family: zapretactivation.FamilyIPv4}, ""},
		{"hysteria-hop-zero", "hysteria2", `"server":"198.18.0.2","server_ports":[":443"]`, zapretactivation.OuterSocket{}, "includes UDP port 0"},
		{"hysteria-hop-invalid", "hysteria2", `"server":"198.18.0.2","server_ports":["443:65536"]`, zapretactivation.OuterSocket{}, "invalid end port"},
		{"vless-logical-udp", "vless", `"server":"proxy.example","server_port":443,"network":"udp","multiplex":{"enabled":true}`, domainTCP("vless"), ""},
		{"vmess-ws", "vmess", `"server":"proxy.example","server_port":443,"transport":{"type":"ws","path":"/socket"}`, domainTCP("vmess"), ""},
		{"trojan-quic", "trojan", `"server":"proxy.example","server_port":443,"transport":{"type":"quic"}`, zapretactivation.OuterSocket{Kind: "trojan", Port: 443, Network: zapretactivation.OuterUDP}, ""},
		{"vless-xhttp-download-detour", "vless", `"server":"proxy.example","server_port":443,"transport":{"type":"xhttp","download":{"server":"proxy.example","server_port":443,"detour":"elsewhere"}}`, zapretactivation.OuterSocket{}, "own detour"},
		{"vless-xhttp-download-port", "vless", `"server":"proxy.example","server_port":443,"transport":{"type":"xhttp","download":{"server":"proxy.example","server_port":8443}}`, zapretactivation.OuterSocket{}, "same server, port and outer transport"},
		{"vless-xhttp-download-network", "vless", `"server":"proxy.example","server_port":443,"transport":{"type":"xhttp","download":{"server":"proxy.example","server_port":443,"tls":{"enabled":true,"alpn":"h3"}}}`, zapretactivation.OuterSocket{}, "same server, port and outer transport"},
		{"vless-xhttp-download-shared", "vless", `"server":"proxy.example","server_port":443,"transport":{"type":"xhttp","download":{"server":"proxy.example","server_port":443,"path":"/download","tls":{"enabled":true,"alpn":"h2"}}},"tls":{"enabled":true,"alpn":["http/1.1"]}`, domainTCP("vless"), ""},
		{"vless-xhttp-http2", "vless", `"server":"proxy.example","server_port":443,"transport":{"type":"xhttp"},"tls":{"enabled":true,"alpn":["h2","h3"]}`, domainTCP("vless"), ""},
		{"vless-xhttp-http3", "vless", `"server":"proxy.example","server_port":443,"transport":{"type":"xhttp"},"tls":{"enabled":true,"alpn":"h3"}`, zapretactivation.OuterSocket{Kind: "vless", Port: 443, Network: zapretactivation.OuterUDP}, ""},
		{"vless-xhttp-plain", "vless", `"server":"proxy.example","server_port":443,"transport":{"type":"xhttp","download":null},"tls":{"enabled":false,"alpn":"h3"}`, domainTCP("vless"), ""},
		{"vless-mkcp", "vless", `"server":"proxy.example","server_port":443,"transport":{"type":"mkcp"},"network":"tcp"`, zapretactivation.OuterSocket{Kind: "vless", Port: 443, Network: zapretactivation.OuterUDP}, ""},
		{"tuic-ipv6", "tuic", `"server":"2001:db8::2","server_port":443,"network":"tcp"`, zapretactivation.OuterSocket{Kind: "tuic", Port: 443, Family: zapretactivation.FamilyIPv6}, ""},
		{"tuic-intermediate", "tuic", `"server":"proxy.example","server_port":443,"detour":"other"`, zapretactivation.OuterSocket{}, "owns egress selection"},
		{"shadowsocks-native", "shadowsocks", `"server":"proxy.example","server_port":443,"network":"tcp"`, zapretactivation.OuterSocket{Kind: "shadowsocks", Port: 443, Network: zapretactivation.OuterTCPUDP}, ""},
		{"shadowsocks-uot", "shadowsocks", `"server":"proxy.example","server_port":443,"udp_over_tcp":true`, domainTCP("shadowsocks"), ""},
		{"shadowsocks-multiplex", "shadowsocks", `"server":"proxy.example","server_port":443,"multiplex":{"enabled":true}`, domainTCP("shadowsocks"), ""},
		{"shadowsocks-obfs", "shadowsocks", `"server":"proxy.example","server_port":443,"plugin":"obfs-local"`, zapretactivation.OuterSocket{Kind: "shadowsocks", Port: 443, Network: zapretactivation.OuterTCPUDP}, ""},
		{"shadowsocks-obfs-tls-uot", "shadowsocks", `"server":"proxy.example","server_port":443,"plugin":"obfs-local","plugin_opts":"obfs=tls","udp_over_tcp":true`, domainTCP("shadowsocks"), ""},
		{"shadowsocks-plugin-default", "shadowsocks", `"server":"proxy.example","server_port":443,"plugin":"v2ray-plugin"`, zapretactivation.OuterSocket{Kind: "shadowsocks", Port: 443, Network: zapretactivation.OuterTCPUDP}, ""},
		{"shadowsocks-plugin-websocket", "shadowsocks", `"server":"proxy.example","server_port":443,"plugin":"v2ray-plugin","plugin_opts":"path=/foo\\;mode=quic;mode=websocket;mode=quic","multiplex":{"enabled":true}`, domainTCP("shadowsocks"), ""},
		{"shadowsocks-plugin-quic", "shadowsocks", `"server":"proxy.example","server_port":443,"plugin":"v2ray-plugin","plugin_opts":"tls;mo\\de=quic;mode=websocket"`, zapretactivation.OuterSocket{Kind: "shadowsocks", Port: 443, Network: zapretactivation.OuterUDP}, ""},
		{"shadowsocks-plugin-unknown", "shadowsocks", `"server":"proxy.example","server_port":443,"plugin":"unknown"`, zapretactivation.OuterSocket{}, "no qualified socket handoff"},
		{"shadowsocks-plugin-invalid", "shadowsocks", `"server":"proxy.example","server_port":443,"plugin":"v2ray-plugin","plugin_opts":"mode="`, zapretactivation.OuterSocket{}, "requires WebSocket or QUIC mode"},
		{"shadowsocks-plugin-invalid-escape", "shadowsocks", `"server":"proxy.example","server_port":443,"plugin":"v2ray-plugin","plugin_opts":"path=/foo\\"`, zapretactivation.OuterSocket{}, "invalid Shadowsocks plugin options"},
		{"socks4a", "socks", `"server":"proxy.example","server_port":443,"version":"4a"`, zapretactivation.OuterSocket{Kind: "socks", Port: 443}, ""},
		{"socks5-uot", "socks", `"server":"proxy.example","server_port":443,"udp_over_tcp":{"enabled":true}`, zapretactivation.OuterSocket{Kind: "socks", Port: 443}, ""},
		{"socks5-negotiated", "socks", `"server":"proxy.example","server_port":443,"network":"tcp"`, zapretactivation.OuterSocket{}, "server-selected relay"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !C.WithQUIC && (tc.kind == C.TypeHysteria || tc.kind == C.TypeHysteria2 || tc.name == "tuic-ipv6" || tc.name == "trojan-quic") {
				t.Skip("requires the QUIC Core build")
			}
			row := model.Outbound{Tag: "outer", Type: tc.kind, Options: json.RawMessage(`{` + tc.fields + `,"zapret":{"outboundRef":"outer","enabled":true,"strategyRef":"proof"}}`)}
			input, enabled, err := zapretRequest(row)
			switch tc.kind {
			case "trusttunnel", "mieru", "sudoku":
				if !registry.Resolve("outbounds", tc.kind).Available() {
					tc.deny = "requires Shtorm Extended"
				}
			case "naive":
				if tc.deny == "" && !registry.Resolve("outbounds", tc.kind).Available() {
					tc.deny = "requires a Core with native Cronet"
				}
			}
			if tc.name == "shadowsocks-plugin-quic" && !C.WithQUIC {
				tc.deny = "does not support the Shadowsocks QUIC plugin mode"
			}
			if strings.HasPrefix(tc.name, "vless-xhttp-") && !registry.ResolveTransport("xhttp").Available() {
				tc.deny = "XHTTP is unavailable in this Core build"
			}
			if tc.name == "vless-mkcp" && !registry.ResolveTransport("mkcp").Available() {
				tc.deny = "mKCP is unavailable in this Core build"
			}
			if tc.deny != "" {
				if err == nil || !strings.Contains(err.Error(), tc.deny) || enabled {
					t.Fatalf("unqualified path crossed the admission boundary: %+v, %v", input, err)
				}
				return
			}
			if err != nil || !enabled || !input.Outer.Equal(tc.want) || !input.Outer.Valid() {
				t.Fatalf("unexpected outer socket: %+v, enabled=%t, %v", input, enabled, err)
			}
			projected, err := projectZapretRuntime(row, false, zapretRouteDefaults{}, func(request zapretactivation.Request) (zapretactivation.Grant, error) {
				return zapretactivation.Grant{Request: request, StrategyRevision: strings.Repeat("a", 64), Generation: strings.Repeat("b", 64)}, nil
			})
			if err != nil || strings.Contains(string(projected.Options), `"zapret"`) || !strings.Contains(string(projected.Options), `"protect_path"`) {
				t.Fatalf("runtime projection did not replace the attachment with admission: %s, %v", projected.Options, err)
			}
			var before, after map[string]json.RawMessage
			if err := json.Unmarshal(row.Options, &before); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(projected.Options, &after); err != nil {
				t.Fatal(err)
			}
			for key, value := range before {
				if key != "zapret" && string(after[key]) != string(value) {
					t.Errorf("native option %q changed: %s -> %s", key, value, after[key])
				}
			}
		})
	}
}

func TestZapretProxyOffPreservesOrdinaryDetour(t *testing.T) {
	for _, kind := range []string{"http", "vless", "tuic", "socks", "shadowsocks", "snell", "naive"} {
		row := model.Outbound{Tag: "outer", Type: kind, Options: json.RawMessage(`{"server":"proxy.example","server_port":443,"detour":"group","zapret":{"outboundRef":"outer","enabled":false,"strategyRef":"proof"}}`)}
		projected, err := projectZapretOutbound(row)
		if err != nil || string(projected.Options) != `{"detour":"group","server":"proxy.example","server_port":443}` {
			t.Fatalf("OFF did not preserve the %s native detour: %s, %v", kind, projected.Options, err)
		}
	}
}
