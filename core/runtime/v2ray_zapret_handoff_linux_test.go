//go:build linux && shtorm_extended && with_quic

package runtime

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestV2RayNativeProtectSocketHandoff(t *testing.T) {
	t.Run("mkcp", func(t *testing.T) {
		testMKCPNativeTLSTrafficAndRetirement(t, func(t *testing.T, outbound map[string]any) {
			outbound["protect_path"] = witnessNativeProtectSockets(t, unix.IPPROTO_UDP, 4)
		})
	})
	testXHTTPNativeTrafficAndRestart(t, []string{"shared-download", "http3"}, func(t *testing.T, mode string, outbound map[string]any) {
		if mode == "http3" {
			outbound["protect_path"] = witnessNativeProtectSockets(t, unix.IPPROTO_UDP, 2)
			return
		}
		// Each generation opens separate upload and download HTTP clients.
		outbound["protect_path"] = witnessNativeProtectSockets(t, unix.IPPROTO_TCP, 4)
	})
}
