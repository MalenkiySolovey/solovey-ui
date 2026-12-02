//go:build linux && !minimal && zapretproof

package nftables

import (
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MalenkiySolovey/solovey-ui/network/planner"
	knft "github.com/google/nftables"
	"github.com/mdlayher/netlink"
	"golang.org/x/sys/unix"
)

func TestZapretPersistentDenyOwner(t *testing.T) {
	parent := os.Getenv("SOLOVEY_TEST_PARENT_NETNS")
	if parent == "" || os.Getenv("SOLOVEY_TEST_PERSISTENT_DENY") != "true" {
		t.Skip("requires a disposable namespace on a kernel with persistent nftables ownership")
	}
	if _, err := probeNamespace(parent); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	probe, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer probe.Close()
	control, err := net.DialUDP("udp4", nil, probe.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	marked, err := net.DialUDP("udp4", nil, probe.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer marked.Close()
	var cookie uint64
	var socketErr error
	raw, err := marked.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.Control(func(fd uintptr) {
		cookie, socketErr = unix.GetsockoptUint64(int(fd), unix.SOL_SOCKET, unix.SO_NETNS_COOKIE)
		if socketErr == nil {
			socketErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_MARK, int(planner.ZapretSocketMarkBit|1))
		}
	}); err != nil || socketErr != nil || cookie == 0 {
		t.Fatalf("fixture mark and namespace: cookie=%d, %v", cookie, errors.Join(err, socketErr))
	}
	checkTraffic := func(deny bool) {
		t.Helper()
		var got [1]byte
		if _, err := marked.Write([]byte{1}); err != nil && (!deny || !errors.Is(err, unix.EPERM)) {
			t.Fatal(err)
		}
		if _, err := control.Write([]byte{2}); err != nil {
			t.Fatal(err)
		}
		if err := probe.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if !deny {
			if n, _, err := probe.ReadFromUDP(got[:]); err != nil || n != 1 || got[0] != 1 {
				t.Fatalf("marked control after retirement: %v, bytes=%d, value=%v", err, n, got)
			}
		}
		if n, _, err := probe.ReadFromUDP(got[:]); err != nil || n != 1 || got[0] != 2 {
			t.Fatalf("ordinary path changed or marked packet escaped: %v, bytes=%d, value=%v", err, n, got)
		}
		if err := probe.SetReadDeadline(time.Now().Add(75 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := probe.ReadFromUDP(got[:]); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("unexpected packet after control: %v, value=%v", err, got)
		}
	}
	checkTraffic(false)
	const boot = "de0d0716-d72e-4300-904b-03c06a2c55ce"
	owner, err := CreatePersistentZapretDeny(ctx, cookie, boot, strings.Repeat("a", 64), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	checkpoint := owner.Checkpoint()
	if err := owner.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	checkTraffic(true)
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	checkTraffic(true)
	other := &knft.Conn{}
	const foreign = "solovey_foreign_deny_fixture"
	other.AddTable(&knft.Table{Name: foreign, Family: knft.TableFamilyINet})
	if err := other.Flush(); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*ZapretDenyCheckpoint){
		"boot":       func(c *ZapretDenyCheckpoint) { c.BootID += "-wrong" },
		"namespace":  func(c *ZapretDenyCheckpoint) { c.Namespace++ },
		"generation": func(c *ZapretDenyCheckpoint) { c.Generation = strings.Repeat("b", 64) },
		"handle":     func(c *ZapretDenyCheckpoint) { c.Handle++ },
		"rules":      func(c *ZapretDenyCheckpoint) { c.RulesSHA = strings.Repeat("c", 64) },
	} {
		invalid := checkpoint
		edit(&invalid)
		if got, err := ReclaimPersistentZapretDeny(ctx, cookie, boot, invalid, nil, false); err == nil {
			_ = got.Close()
			t.Fatalf("adopted deny with a changed %s checkpoint", name)
		}
	}
	if err := testPersistentDenyStaleFence(t, cookie); !errors.Is(err, unix.ERESTART) {
		t.Fatalf("stale nftables generation was not rejected: %v", err)
	}
	checkTraffic(true)
	reclaimed, err := ReclaimPersistentZapretDeny(ctx, cookie, boot, checkpoint, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reclaimed.Close()
	if reclaimed.Checkpoint() != checkpoint || reclaimed.Verify(ctx) != nil {
		t.Fatal("reclaimed deny changed its checkpoint")
	}
	if got, err := ReclaimPersistentZapretDeny(ctx, cookie, boot, checkpoint, nil, false); err == nil {
		_ = got.Close()
		t.Fatal("a second owner took a live deny")
	}
	checkTraffic(true)
	if err := reclaimed.Retire(ctx); err != nil {
		t.Fatal(err)
	}
	checkTraffic(false)
	tables, err := other.ListTables()
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, table := range tables {
		if table.Family == knft.TableFamilyINet && table.Name == foreign {
			found = true
		}
		if table.Name == planner.ZapretDenyTable {
			t.Fatal("the retired deny is still installed")
		}
	}
	if !found {
		t.Fatal("retiring the deny removed a foreign table")
	}
	t.Logf("PERSISTENT_DENY_OWNER=PASS handle=%d continuous_deny=true foreign_preserved=true stale_rejected=true", checkpoint.Handle)
}

func testPersistentDenyStaleFence(t *testing.T, namespace uint64) error {
	t.Helper()
	conn, err := netlink.Dial(unix.NETLINK_NETFILTER, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := checkZapretTableNamespace(conn, namespace); err != nil {
		t.Fatal(err)
	}
	table := &ZapretOwnedTable{conn: conn}
	if err := table.setDeadline(t.Context()); err != nil {
		t.Fatal(err)
	}
	stale, err := zapretNFTGeneration(conn)
	if err != nil {
		t.Fatal(err)
	}
	other := &knft.Conn{}
	other.AddTable(&knft.Table{Name: "solovey_stale_fence_fixture", Family: knft.TableFamilyINet})
	if err := other.Flush(); err != nil {
		t.Fatal(err)
	}
	claim, err := zapretNFTMessage(unix.NFT_MSG_NEWTABLE, netlink.Acknowledge,
		zapretNftString(unix.NFTA_TABLE_NAME, planner.ZapretDenyTable), zapretNftUint32(unix.NFTA_TABLE_FLAGS, nftPersistentOwner))
	if err != nil {
		t.Fatal(err)
	}
	_, err = mutatePersistentZapretDeny(t.Context(), table, stale, claim)
	return err
}
