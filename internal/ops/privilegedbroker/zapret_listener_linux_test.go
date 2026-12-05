//go:build linux && !minimal

package privilegedbroker

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AviaryDevs/solovey-ui/internal/zapretactivation"
	"golang.org/x/sys/unix"
)

func TestZapretOpenWrtRuntimeSockets(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires a root-owned, isolated OpenWrt runtime tree")
	}
	for _, test := range []struct {
		name          string
		runLink       string
		varLink       string
		tmpMode       os.FileMode
		runMode       os.FileMode
		wrongRunOwner bool
		allow         bool
	}{
		{"pinned OpenWrt aliases", "/var/run", "tmp", os.ModeSticky | 0o777, 0o755, false, true},
		{"unexpected run alias", "/tmp/run", "tmp", os.ModeSticky | 0o777, 0o755, false, false},
		{"unexpected var alias", "/var/run", "/tmp", os.ModeSticky | 0o777, 0o755, false, false},
		{"nonsticky tmp", "/var/run", "tmp", 0o777, 0o755, false, false},
		{"writable run", "/var/run", "tmp", os.ModeSticky | 0o777, 0o777, false, false},
		{"unowned run", "/var/run", "tmp", os.ModeSticky | 0o777, 0o755, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "tmp/run/solovey-ui"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(filepath.Join(root, "tmp"), test.tmpMode); err != nil {
				t.Fatal(err)
			}
			run := filepath.Join(root, "tmp/run")
			if err := os.Chmod(run, test.runMode); err != nil {
				t.Fatal(err)
			}
			if test.wrongRunOwner {
				if err := os.Chown(run, 65534, 0); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(test.varLink, filepath.Join(root, "var")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(test.runLink, filepath.Join(root, "run")); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestZapretOpenWrtRuntimeSocketChild$", "-test.v")
			cmd.Env = append(os.Environ(), "SUI_TEST_ZAPRET_RUNTIME_ROOT="+root)
			if test.allow {
				cmd.Env = append(cmd.Env, "SUI_TEST_ZAPRET_RUNTIME_ALLOW=1")
			}
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("OpenWrt runtime socket fixture: %v\n%s", err, out)
			}
		})
	}
}

func TestZapretOpenWrtRuntimeSocketChild(t *testing.T) {
	root := os.Getenv("SUI_TEST_ZAPRET_RUNTIME_ROOT")
	if root == "" {
		t.Skip("socket ancestry fixture subprocess only")
	}
	if err := unix.Chroot(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir("/"); err != nil {
		t.Fatal(err)
	}
	const gid = 65534
	if err := makeZapretSocketRoot(gid, false); !errors.Is(err, errZapretSocketAncestry) {
		t.Fatalf("systemd must reject a runtime alias: %v", err)
	}
	err := makeZapretSocketRoot(gid, true)
	if os.Getenv("SUI_TEST_ZAPRET_RUNTIME_ALLOW") != "1" {
		if !errors.Is(err, errZapretSocketAncestry) {
			t.Fatalf("unsafe procd ancestry should be denied before mkdir: %v", err)
		}
		if _, err := os.Lstat("/tmp/run/solovey-ui/zapret"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("denial changed the backing path: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	generation := strings.Repeat("a", 64)
	request := zapretactivation.Request{OutboundRevision: generation}
	grant := zapretactivation.Grant{Request: request, StrategyRevision: generation, Generation: generation}
	protectPath, ok := grant.ProtectPath(request)
	if !ok {
		t.Fatal("fixture grant has no client path")
	}
	endpoints, err := bindZapretSocketBatch(t.Context(), zapretSocketRoot, gid, []ZapretSocketGrant{{Generation: generation, procd: true}})
	if err != nil || len(endpoints) != 1 {
		t.Fatalf("cannot bind Direct socket on OpenWrt: %v", err)
	}
	checkZapretAliasSocket(t, endpoints[0], protectPath, gid)
	tunPath, ok := zapretactivation.TUNSocketPath(generation)
	if !ok {
		t.Fatal("fixture batch has no client TUN path")
	}
	tun, err := bindZapretEndpoint(t.Context(), zapretSocketRoot, gid, "t-", generation, true)
	if err != nil {
		t.Fatal(err)
	}
	checkZapretAliasSocket(t, tun, tunPath, gid)
	if err := os.Chmod(zapretSocketRoot, 0o770); err != nil {
		t.Fatal(err)
	}
	if endpoint, err := bindZapretEndpoint(t.Context(), zapretSocketRoot, gid, "t-", generation, true); err == nil || endpoint != nil {
		t.Fatal("procd admitted a writable socket directory")
	}
}

func checkZapretAliasSocket(t *testing.T, endpoint *standaloneSocket, logicalPath string, gid uint32) {
	t.Helper()
	t.Cleanup(func() { _ = endpoint.close() })
	physicalPath := filepath.Join("/tmp", logicalPath)
	if got, err := inspectStandaloneSocket(physicalPath, gid); err != nil || got != endpoint.identity {
		t.Fatalf("logical and physical sockets differ: %v", err)
	}
	client, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: logicalPath, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	_ = client.Close()
	if err := endpoint.close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(physicalPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("owned socket was not retired: %v", err)
	}
}
