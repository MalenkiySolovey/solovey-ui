//go:build shtorm_extended

package singboxconfig

import (
	"crypto/ed25519"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-ui/internal/zapretactivation"
	"github.com/ameshkov/dnsstamps"
)

func TestZapretDNSCryptUsesSelectedStampEndpoint(t *testing.T) {
	for _, tc := range []struct {
		address string
		port    uint16
		family  zapretactivation.DNSFamily
	}{
		{"192.0.2.1", 443, zapretactivation.DNSFamilyIPv4},
		{"[2001:db8::1]", 443, zapretactivation.DNSFamilyIPv6},
		{"[2001:db8::1]:8443", 8443, zapretactivation.DNSFamilyIPv6},
		{"[::ffff:192.0.2.1]:9443", 9443, zapretactivation.DNSFamilyIPv4},
	} {
		t.Run(tc.address, func(t *testing.T) {
			stamp := testDNSCryptStamp(tc.address)
			config := fmt.Appendf(nil, `{"dns":{"servers":[
				{"type":"sdns","tag":"protected","stamp":%q,"server":"192.0.2.5","server_port":53,"detour":"direct"},
				{"type":"sdns","tag":"implicit","stamp":%q},
				{"type":"fallback","servers":["protected","implicit"]}
			]}}`, stamp, stamp)
			got, err := zapretDNSRequirements(config, map[string]bool{"direct": true}, false)
			want := map[string][]zapretactivation.DNSPathRequirement{
				"direct": {{Port: tc.port, Family: tc.family, DatagramOnly: true}},
			}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("DNSCrypt must use the stamp's explicit UDP scope, not a hint or fallback: %v, %v", got, err)
			}
		})
	}
}

func TestZapretDNSCryptRejectsUnusableDirectStamp(t *testing.T) {
	for _, stamp := range []string{
		"sdns://", testDNSCryptStamp("192.0.2.1:0"), testDNSCryptStamp("not-a-literal.example:8443"),
	} {
		config := fmt.Appendf(nil, `{"dns":{"servers":[{"type":"sdns","stamp":%q,"detour":"direct"}]}}`, stamp)
		if _, err := zapretDNSRequirements(config, map[string]bool{"direct": true}, false); err == nil ||
			!strings.Contains(err.Error(), "dns_zapret_dnscrypt_stamp_invalid") || strings.Contains(err.Error(), stamp) {
			t.Fatalf("expected safe stamp diagnostic, got %v", err)
		}
	}
	if err := validateDialedDNSDetours([]byte(`{"dns":{"servers":[{"type":"sdns","detour":"missing"}]}}`), nil, true); err == nil ||
		!strings.Contains(err.Error(), "dns_detour_missing") {
		t.Fatalf("explicit DNSCrypt detour was not checked: %v", err)
	}
}

func testDNSCryptStamp(address string) string {
	stamp := dnsstamps.ServerStamp{
		Proto: dnsstamps.StampProtoTypeDNSCrypt, ServerAddrStr: address,
		ServerPk: make([]byte, ed25519.PublicKeySize), ProviderName: "2.dnscrypt-cert.example",
	}
	return stamp.String()
}
