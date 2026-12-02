//go:build linux && !minimal

package privilegedbroker

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/MalenkiySolovey/solovey-ui/network/planner"
	"github.com/google/nftables"
	"golang.org/x/sys/unix"
)

const (
	zapretFW4Config    = "/etc/solovey-ui/fw4-coexistence"
	zapretFW4Lock      = "/var/run/fw4.lock"
	zapretFW4Mark      = "solovey_zapret_fw4_v1"
	zapretFW4Templates = "/usr/share/firewall4/templates"
)

// The order and bytes are verified by the platform overlay qualification.
// Use package bytes, not a checkout that may convert line endings. The
// standard and FriendlyWrt variants differ in the vendor templates.
var zapretFW4Files = []string{
	"/etc/init.d/firewall",
	"/sbin/fw4",
	"/usr/share/firewall4/main.uc",
	"/usr/share/ucode/fw4.uc",
}

// Only accept exact package-owned renderers, not an nft table with a
// convincing name or a root-owned file claiming an unknown package is safe.
const (
	zapretFW4OpenWrtDigest  = "db732934f2230791ed835e91ad1b78506ecdcdbd861c29ad6d96940feb5c7d90"
	zapretFW4FriendlyDigest = "29cff01050551e2fa7e409fa81ef7dc72a08f659534cd8206d1e94ffcd224630"
)

func verifyZapretFW4(get func(string, int64) ([]byte, error), list func(string) ([]os.DirEntry, error)) bool {
	config, err := get(zapretFW4Config, 64)
	if err != nil || string(config) != "solovey-zapret-fw4/v1\n" {
		return false
	}
	templates, err := list(zapretFW4Templates)
	if err != nil {
		return false
	}
	files := append([]string(nil), zapretFW4Files...)
	for _, file := range templates {
		files = append(files, zapretFW4Templates+"/"+file.Name())
	}
	return checkZapretFW4Files(files, get)
}

func checkZapretFW4Files(files []string, get func(string, int64) ([]byte, error)) bool {
	hash := sha256.New()
	for _, path := range files {
		data, err := get(path, 256<<10)
		if err != nil {
			return false
		}
		blob := sha256.Sum256(data)
		_, _ = hash.Write([]byte(path))
		_, _ = hash.Write([]byte{0})
		_, _ = hash.Write(blob[:])
	}
	switch fmt.Sprintf("%x", hash.Sum(nil)) {
	case zapretFW4OpenWrtDigest, zapretFW4FriendlyDigest:
		return true
	default:
		return false
	}
}

// Keep fw4's exclusive reload/stop lock out of the gap between reading the
// current policy and creating the retained deny that prevents legacy reload.
// A systemd installation never receives this exception.
func (l installedZapretLayout) lockFW4(ctx context.Context, tun *planner.ZapretTUNScope) (*os.File, error) {
	if !l.procd() {
		return nil, nil
	}
	_, binary := os.Lstat("/sbin/fw4")
	_, config := os.Lstat(zapretFW4Config)
	if errors.Is(binary, os.ErrNotExist) && errors.Is(config, os.ErrNotExist) {
		return nil, nil
	}
	if tun != nil {
		return nil, fmt.Errorf("%w: the verified firewall4 contract covers local sockets, not TUN or forwarding", errZapretForeignHooks)
	}
	if binary != nil || config != nil {
		return nil, fmt.Errorf("%w: requires an explicitly provisioned firewall4 coexistence overlay", errZapretForeignHooks)
	}
	fd, err := unix.Open(zapretFW4Lock, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("%w: firewall4 has not started the verified policy", errZapretForeignHooks)
	}
	f := os.NewFile(uintptr(fd), zapretFW4Lock)
	if err := lockZapretFW4(ctx, f); err != nil {
		_ = f.Close()
		return nil, err
	}
	if !verifyZapretFW4(readZapretAsset, os.ReadDir) {
		_ = f.Close()
		return nil, fmt.Errorf("%w: installed firewall4 overlay or coexistence configuration does not match the qualified source", errZapretForeignHooks)
	}
	return f, nil
}

func lockZapretFW4(ctx context.Context, file *os.File) error {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || !rootOwnedZapretAsset(info) {
		return fmt.Errorf("%w: unsafe firewall4 lifecycle lock", errZapretForeignHooks)
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		err = unix.Flock(int(file.Fd()), unix.LOCK_SH|unix.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EINTR) {
			return fmt.Errorf("%w: unable to acquire firewall4 lifecycle lock", errZapretForeignHooks)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
		}
	}
	return fmt.Errorf("%w: firewall4 lifecycle is busy: %w", errZapretForeignHooks, ctx.Err())
}

type zapretFW4Hook struct {
	hook     *nftables.ChainHook
	priority int32
	typeName nftables.ChainType
}

var zapretFW4Hooks = map[string]zapretFW4Hook{
	"input":              {nftables.ChainHookInput, 0, nftables.ChainTypeFilter},
	"forward":            {nftables.ChainHookForward, 0, nftables.ChainTypeFilter},
	"output":             {nftables.ChainHookOutput, 0, nftables.ChainTypeFilter},
	"prerouting":         {nftables.ChainHookPrerouting, 0, nftables.ChainTypeFilter},
	"dstnat":             {nftables.ChainHookPrerouting, -100, nftables.ChainTypeNAT},
	"srcnat":             {nftables.ChainHookPostrouting, 100, nftables.ChainTypeNAT},
	"raw_prerouting":     {nftables.ChainHookPrerouting, -300, nftables.ChainTypeFilter},
	"raw_output":         {nftables.ChainHookOutput, -300, nftables.ChainTypeFilter},
	"mangle_prerouting":  {nftables.ChainHookPrerouting, -150, nftables.ChainTypeFilter},
	"mangle_postrouting": {nftables.ChainHookPostrouting, -150, nftables.ChainTypeFilter},
	"mangle_input":       {nftables.ChainHookInput, -150, nftables.ChainTypeFilter},
	"mangle_output":      {nftables.ChainHookOutput, -150, nftables.ChainTypeRoute},
	"mangle_forward":     {nftables.ChainHookForward, -150, nftables.ChainTypeFilter},
}

func zapretFW4Chain(chain *nftables.Chain) bool {
	return chain.Table.Family == nftables.TableFamilyINet && chain.Table.Name == "fw4"
}

func verifiedZapretFW4Hooks(chains []*nftables.Chain) bool {
	var marker, input, output bool
	for _, chain := range chains {
		if !zapretFW4Chain(chain) {
			continue
		}
		if chain.Hooknum == nil {
			marker = marker || chain.Name == zapretFW4Mark
			continue
		}
		hook, known := zapretFW4Hooks[chain.Name]
		if !known || chain.Priority == nil || int32(*chain.Priority) != hook.priority || *chain.Hooknum != *hook.hook || chain.Type != hook.typeName {
			return false
		}
		input = input || chain.Name == "input"
		output = output || chain.Name == "output"
	}
	return marker && input && output
}
