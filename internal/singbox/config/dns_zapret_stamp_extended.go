//go:build shtorm_extended

package singboxconfig

import (
	"crypto/ed25519"
	"net/netip"

	"github.com/ameshkov/dnsstamps"
)

func dnsCryptStampEndpoint(value string) (netip.AddrPort, bool) {
	// Use the resolver's pinned stamp parser, including its omitted-port rule.
	// The provider name is a certificate lookup name, not a dial address.
	stamp, err := dnsstamps.NewServerStampFromString(value)
	if err != nil || stamp.Proto != dnsstamps.StampProtoTypeDNSCrypt || len(stamp.ServerPk) != ed25519.PublicKeySize || stamp.ProviderName == "" {
		return netip.AddrPort{}, false
	}
	endpoint, err := netip.ParseAddrPort(stamp.ServerAddrStr)
	return endpoint, err == nil && endpoint.Port() != 0
}
