//go:build linux && !minimal && zapretproof

package privilegedbroker

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/MalenkiySolovey/solovey-ui/network/nftables"
	"github.com/MalenkiySolovey/solovey-ui/network/planner"
	knft "github.com/google/nftables"
	"golang.org/x/sys/unix"
)

func TestZapretPersistentDenyJournal(t *testing.T) {
	parent := os.Getenv("SOLOVEY_TEST_PARENT_NETNS")
	if parent == "" || os.Getenv("SOLOVEY_TEST_PERSISTENT_DENY") != "true" {
		t.Skip("requires a disposable loopback namespace with persistent nftables ownership")
	}
	self, nsErr := os.Readlink("/proc/self/ns/net")
	ifaces, ifaceErr := net.Interfaces()
	if nsErr != nil || ifaceErr != nil || self == parent || len(ifaces) != 1 || ifaces[0].Flags&net.FlagLoopback == 0 || os.Geteuid() != 0 {
		t.Fatal("retained-deny journal test requires root and loopback-only isolation")
	}
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	namespace, err := unix.GetsockoptUint64(fd, unix.SOL_SOCKET, unix.SO_NETNS_COOKIE)
	_ = unix.Close(fd)
	if err != nil || namespace == 0 {
		t.Fatalf("cannot observe test namespace: %d %v", namespace, err)
	}
	boot, err := currentBootID()
	if err != nil {
		t.Fatal(err)
	}
	peer := Digest([]byte("attested process"))
	newPeer := Digest([]byte("restarted attested process"))
	drained := func(context.Context) error { return nil }
	reopen := func(t *testing.T, root string) *FileJournal {
		t.Helper()
		j, err := openTestJournal(root, boot)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	record := func(t *testing.T, j *FileJournal, state string) zapretDenyRecord {
		t.Helper()
		j.mu.Lock()
		defer j.mu.Unlock()
		r, err := j.currentZapretDenyLocked(t.Context(), namespace, peer)
		if err != nil || r.State != state {
			t.Fatalf("journal state: got %q, want %q: %v", r.State, state, err)
		}
		return r
	}
	open := func(t *testing.T, j *FileJournal) *nftables.PersistentZapretDeny {
		t.Helper()
		deny, err := j.openPersistentZapretDeny(t.Context(), namespace, newPeer, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = deny.Close() })
		return deny
	}
	retire := func(t *testing.T, j *FileJournal, deny *nftables.PersistentZapretDeny, drain func(context.Context) error) {
		t.Helper()
		if err := j.retirePersistentZapretDeny(t.Context(), namespace, newPeer, deny, drain); err != nil {
			t.Fatal(err)
		}
		record(t, j, "")
	}
	assertAbsent := func(t *testing.T) {
		t.Helper()
		if absent, err := nftables.PersistentZapretDenyAbsent(t.Context(), namespace); err != nil || !absent {
			t.Fatalf("retained deny still exists: %v", err)
		}
	}

	t.Run("lost create ACK cannot authorize a grant", func(t *testing.T) {
		j := reopen(t, testJournalRoot(t))
		intent := newZapretDenyRecord(boot, namespace, nil, false)
		if err := j.retainZapretDenyLocked(t.Context(), intent, peer); err != nil {
			t.Fatal(err)
		}
		initial, err := nftables.CreatePersistentZapretDeny(t.Context(), namespace, boot, intent.Generation, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		old := initial.Checkpoint()
		if err := initial.Close(); err != nil {
			t.Fatal(err)
		}
		j = reopen(t, j.root)
		record(t, j, zapretDenyCreating)
		denied := open(t, j)
		checkpoint := denied.Checkpoint()
		if checkpoint.Handle == old.Handle || checkpoint.Generation == old.Generation || record(t, j, zapretDenyHeld).ZapretDenyCheckpoint != checkpoint {
			t.Fatal("uncommitted table was granted or fresh handle was not retained")
		}
		retire(t, j, denied, drained)
		assertAbsent(t)
	})

	t.Run("torn checkpoint and subsequent owner restart", func(t *testing.T) {
		j := reopen(t, testJournalRoot(t))
		failDenyJournalAppend(j, 2) // The intent is durable; the checkpoint tears.
		if deny, err := j.openPersistentZapretDeny(t.Context(), namespace, peer, nil, false); deny != nil || !errors.Is(err, io.ErrShortWrite) {
			t.Fatalf("torn checkpoint authorized a grant: %v", err)
		}
		j = reopen(t, j.root)
		record(t, j, zapretDenyCreating)
		deny := open(t, j)
		checkpoint := deny.Checkpoint()
		if err := deny.Close(); err != nil {
			t.Fatal(err)
		}
		j = reopen(t, j.root)
		if _, err := j.openPersistentZapretDeny(t.Context(), namespace+1, newPeer, nil, false); publicCode(err) != CodeRecoveryRequired {
			t.Fatalf("namespace mismatch reauthorized the retained deny: %v", err)
		}
		if _, err := j.openPersistentZapretDeny(t.Context(), namespace, newPeer, nil, true); publicCode(err) != CodeRecoveryRequired {
			t.Fatalf("scope mismatch reauthorized the retained deny: %v", err)
		}
		deny = open(t, j)
		if deny.Checkpoint() != checkpoint || deny.Verify(t.Context()) != nil {
			t.Fatal("reopened journal did not reclaim the exact checkpoint")
		}
		drainErr := errors.New("a marked socket still exists")
		if err := j.retirePersistentZapretDeny(t.Context(), namespace, peer, deny, func(context.Context) error { return drainErr }); !errors.Is(err, drainErr) {
			t.Fatalf("drain refusal was lost: %v", err)
		}
		record(t, j, zapretDenyHeld)
		if err := deny.Verify(t.Context()); err != nil {
			t.Fatalf("drain refusal lost deny: %v", err)
		}
		failDenyJournalAppend(j, 2) // Retirement is durable; only completion tears.
		if err := j.retirePersistentZapretDeny(t.Context(), namespace, peer, deny, drained); !errors.Is(err, io.ErrShortWrite) {
			t.Fatalf("torn retirement completion was acknowledged: %v", err)
		}
		assertAbsent(t)
		j = reopen(t, j.root)
		record(t, j, zapretDenyRetiring)
		if _, err := j.openPersistentZapretDeny(t.Context(), namespace, newPeer, nil, false); publicCode(err) != CodeRecoveryRequired {
			t.Fatalf("pending retirement permitted admission: %v", err)
		}
		retire(t, j, nil, func(context.Context) error {
			t.Fatal("retirement re-drained an already removed generation")
			return nil
		})
		assertAbsent(t)
	})

	t.Run("same name is not an interrupted create", func(t *testing.T) {
		j := reopen(t, testJournalRoot(t))
		intent := newZapretDenyRecord(boot, namespace, nil, false)
		if err := j.retainZapretDenyLocked(t.Context(), intent, peer); err != nil {
			t.Fatal(err)
		}
		nft := &knft.Conn{}
		foreign := &knft.Table{Family: knft.TableFamilyINet, Name: planner.ZapretDenyTable}
		nft.AddTable(foreign)
		if err := nft.Flush(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { nft.DelTable(foreign); _ = nft.Flush() })
		if got, err := j.openPersistentZapretDeny(t.Context(), namespace, peer, nil, false); got != nil || err == nil {
			t.Fatalf("adopted a foreign table: %v", err)
		}
		if err := j.retirePersistentZapretDeny(t.Context(), namespace, peer, nil, drained); err == nil {
			t.Fatal("retired a foreign table")
		}
		if _, err := nft.ListTableOfFamily(foreign.Name, foreign.Family); err != nil {
			t.Fatalf("foreign table was changed: %v", err)
		}
	})

	t.Run("a deny table with no journal cannot be retired", func(t *testing.T) {
		j := reopen(t, testJournalRoot(t))
		nft := &knft.Conn{}
		foreign := &knft.Table{Family: knft.TableFamilyINet, Name: planner.ZapretDenyTable}
		nft.AddTable(foreign)
		if err := nft.Flush(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { nft.DelTable(foreign); _ = nft.Flush() })
		if err := j.retirePersistentZapretDeny(t.Context(), namespace, peer, nil, drained); publicCode(err) != CodeRecoveryRequired {
			t.Fatalf("retirement without journal authority: %v", err)
		}
		if absent, err := nftables.PersistentZapretDenyAbsent(t.Context(), namespace); err != nil || absent {
			t.Fatalf("the unowned table was not preserved: absent=%t, %v", absent, err)
		}
	})

	t.Run("natural drain retains the exact deny for orphaned TCP", func(t *testing.T) {
		j := reopen(t, testJournalRoot(t))
		listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		client, err := net.DialTCP("tcp4", nil, listener.Addr().(*net.TCPAddr))
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		receiver, err := listener.AcceptTCP()
		if err != nil {
			t.Fatal(err)
		}
		defer receiver.Close()
		raw, err := client.SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		var markErr error
		if err := raw.Control(func(fd uintptr) {
			markErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_MARK, int(planner.ZapretSocketMarkBit|1))
		}); err != nil || markErr != nil {
			t.Fatal(errors.Join(err, markErr))
		}

		var observed [1]byte
		receive := func(timeout time.Duration) error {
			if err := receiver.SetReadDeadline(time.Now().Add(timeout)); err != nil {
				return err
			}
			_, err := io.ReadFull(receiver, observed[:])
			return err
		}
		if _, err := client.Write([]byte{'a'}); err != nil {
			t.Fatal(err)
		}
		if err := receive(time.Second); err != nil || observed[0] != 'a' {
			t.Fatalf("marked path before deny: %q %v", observed[0], err)
		}

		deny := open(t, j)
		checkpoint := deny.Checkpoint()
		drain := func(ctx context.Context) error { return inspectZapretTCPDrain(ctx, 0, false) }
		if _, err := client.Write([]byte{'b'}); err != nil {
			t.Fatal(err)
		}
		if err := client.Close(); err != nil {
			t.Fatal(err)
		}
		// The peer got neither the buffered byte nor EOF. The kernel-owned
		// flow must stay denied even after its last descriptor has closed.
		if err := receive(75 * time.Millisecond); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("buffered payload escaped or TCP closed too early: %q %v", observed[0], err)
		}
		if err := j.retirePersistentZapretDeny(t.Context(), namespace, peer, deny, drain); !errors.Is(err, errZapretTCPStillDraining) {
			t.Fatalf("drain did not refuse an orphaned marked TCP flow: %v", err)
		}
		if err := deny.Verify(t.Context()); err != nil || record(t, j, zapretDenyHeld).ZapretDenyCheckpoint != checkpoint {
			t.Fatalf("the journal did not retain the same deny: %v", err)
		}
		// The unmarked peer ends its own connection; no socket destruction
		// request, global timeout change or forced removal is needed.
		if err := receiver.SetLinger(0); err != nil {
			t.Fatal(err)
		}
		if err := receiver.Close(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		for {
			err := drain(ctx)
			if err == nil {
				break
			}
			if !errors.Is(err, errZapretTCPStillDraining) || ctx.Err() != nil {
				t.Fatalf("marked flow did not drain: %v", err)
			}
			time.Sleep(20 * time.Millisecond)
		}
		retire(t, j, deny, drain)
		assertAbsent(t)
		t.Log("PERSISTENT_DENY_NATURAL_TCP_DRAIN=PASS")
	})
	t.Log("PERSISTENT_DENY_JOURNAL=PASS create_ack_lost=true held_reclaimed=true retirement_ack_lost=true foreign_preserved=true")
}

func failDenyJournalAppend(j *FileJournal, n int) {
	open := j.fs.openFile
	j.fs.openFile = func(path string, flags int, mode os.FileMode) (journalFile, error) {
		f, err := open(path, flags, mode)
		if err == nil && path == j.path && flags&os.O_APPEND != 0 {
			n--
			if n == 0 {
				return &faultJournalFile{journalFile: f, fault: "short-write"}, nil
			}
		}
		return f, err
	}
}
