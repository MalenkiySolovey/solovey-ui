//go:build linux && with_gvisor

package runtime

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"

	M "github.com/sagernet/sing/common/metadata"
	"golang.org/x/sys/unix"
)

func TestWireGuardExplicitOuterDetourAgainstKernelPeer(t *testing.T) {
	stage := os.Getenv("SOLOVEY_WG_STAGE")
	if stage == "" {
		t.Skip("requires the isolated kernel WireGuard peer")
	}
	private, peer := os.Getenv("SOLOVEY_WG_PRIVATE"), os.Getenv("SOLOVEY_WG_PEER")
	if private == "" || peer == "" {
		t.Fatal("fixture keys missing")
	}
	// Official rejects a detour to an empty Direct outbound. Keep the
	// fixture's physical egress explicit in every stage.
	direct := map[string]any{"type": "direct", "tag": "peer-egress", "bind_interface": "wireouter"}
	switch stage {
	case "off":
	case "admitted", "refused":
		direct["protect_path"] = witnessNativeProtectSocketDecision(t, unix.IPPROTO_UDP, 1, stage == "admitted")
	default:
		t.Fatalf("unexpected fixture stage %q", stage)
	}
	config, err := json.Marshal(map[string]any{
		"log": map[string]any{"level": "debug"},
		"route": map[string]any{"auto_detect_interface": true},
		"outbounds": []any{direct},
		"endpoints": []any{map[string]any{
			"type": "wireguard", "tag": "client-wg", "address": "10.91.0.1/30", "detour": "peer-egress",
			"private_key": private, "workers": 2,
			"peers": []any{map[string]any{"public_key": peer, "allowed_ips": "10.91.0.2/32", "address": "198.18.0.2", "port": 45124}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	core := NewCore()
	if err := core.Start(config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := core.Stop(); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	conn, err := core.DialOutbound(ctx, "client-wg", "tcp", M.ParseSocksaddr("10.91.0.2:19082"))
	if conn != nil {
		defer conn.Close()
	}
	if stage == "refused" {
		if err == nil || conn != nil {
			t.Fatal("refused protect_path returned an inner connection")
		}
		return
	}
	if err != nil {
		t.Fatal("dial through WireGuard:", err)
	}
	if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "peer"); err != nil {
		t.Fatal(err)
	}
	var response [4]byte
	if _, err := io.ReadFull(conn, response[:]); err != nil || string(response[:]) != "peer" {
		t.Fatalf("kernel peer TCP echo: %q, %v", response, err)
	}
}
