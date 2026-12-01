//go:build !shtorm_extended

package singboxconfig

import "net/netip"

func dnsCryptStampEndpoint(string) (netip.AddrPort, bool) {
	return netip.AddrPort{}, false
}
