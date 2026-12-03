//go:build linux

package updatebroker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/AviaryDevs/solovey-backend/storage/restorestate"
	broker "github.com/AviaryDevs/solovey-ui/internal/ops/privilegedbroker"
)

const testRollbackDatabase = "verified predecessor database fixture"

func stageTestDatabaseRollback(t *testing.T, h *Host, operation string, identity ReleaseIdentityV1) RollbackResultV1 {
	t.Helper()
	current, err := CurrentRollbackGeneration(h.ReleaseRoot)
	if err != nil {
		t.Fatal(err)
	}
	if h.rollbackDBPathForTest == "" {
		h.rollbackDBPathForTest = filepath.Join(t.TempDir(), "solovey-ui.db")
	}
	request := RollbackRequestV1{Release: identity, RollbackRef: SemanticReference("rollback", operation, identity.ManifestDigest),
		ReasonCode: "test_rollback", Database: &RollbackDatabaseV1{BackupDigest: updateDigest("rehearsed backup"), DatabaseDigest: updateDigest(testRollbackDatabase)}}
	payload, digest, err := broker.MarshalPayload(request)
	if err != nil {
		t.Fatal(err)
	}
	peer := broker.PeerIdentity{PID: 42, UID: uint32(os.Getuid()), Executable: filepath.Join(h.ReleaseRoot, current, "solovey-ui")}
	value, err := h.rollback(t.Context(), broker.Request{OperationID: operation, Payload: payload, PayloadDigest: digest}, peer)
	if err != nil {
		t.Fatal(err)
	}
	result := value.(RollbackResultV1)
	if result.RolledBack {
		return result
	}
	// Repeat exactly after losing the first reply. The new request must admit
	// the same transfer without changing the generation or high-water.
	value, err = h.rollback(t.Context(), broker.Request{OperationID: operation, Payload: payload, PayloadDigest: digest}, peer)
	if err != nil || result.Database == nil || value.(RollbackResultV1).Database == nil || *value.(RollbackResultV1).Database != *result.Database {
		t.Fatalf("rollback handoff retry changed: %#v, %v", value, err)
	}
	return result
}

func commitTestRollbackDatabase(t *testing.T, h *Host, binding RollbackHandoffV1) {
	t.Helper()
	path := h.rollbackDBPathForTest
	stage := restorestate.StagingPath(path)
	for name, data := range map[string]string{path: "current database", stage: testRollbackDatabase} {
		if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := restorestate.Begin(path, binding.Database.DatabaseDigest); err != nil {
		t.Fatal(err)
	}
	if err := restorestate.Transition(path, restorestate.StateStaged, restorestate.StateLiveMovePending); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, restorestate.FallbackPath(path)); err != nil {
		t.Fatal(err)
	}
	if err := restorestate.Transition(path, restorestate.StateLiveMovePending, restorestate.StateCandidatePending); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(stage, path); err != nil {
		t.Fatal(err)
	}
	if err := restorestate.MarkCommitted(path); err != nil {
		t.Fatal(err)
	}
}

func verifyDatabaseRollback(t *testing.T, h *Host, operation string, identity ReleaseIdentityV1) RollbackResultV1 {
	t.Helper()
	result := stageTestDatabaseRollback(t, h, operation, identity)
	if result.Database == nil {
		return result
	}
	commitTestRollbackDatabase(t, h, *result.Database)
	runtime := nativeMaintenanceRuntime{host: h, restartBoth: func(context.Context) error { return nil }}
	if err := runtime.reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestDatabaseRollbackWatchRecoversBeforeAndAfterCurrentSwitch(t *testing.T) {
	fixture := newRollbackBrokerFixture(t)
	h := fixture.host
	op := "update-operation:database-crash-recovery"
	fixture.stageAndPrepare(t, op, fixture.next)
	if _, err := fixture.activate(op, fixture.next); err != nil {
		t.Fatal(err)
	}
	before := fixture.load(t)
	result := stageTestDatabaseRollback(t, h, op, fixture.next)
	if result.Database == nil || result.RolledBack {
		t.Fatal("database handoff was reported as a completed rollback")
	}
	assertCurrent := func(expected string) {
		t.Helper()
		if current, err := CurrentRollbackGeneration(h.ReleaseRoot); err != nil || current != expected {
			t.Fatalf("current generation = %q, expected %q: %v", current, expected, err)
		}
	}
	// Reopen broker state before the Panel commits the SQLite generation.
	lock, err := LockRollbackDatabase(t.Context(), h.rollbackDBPathForTest)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	runtime := nativeMaintenanceRuntime{host: h, restartBoth: func(context.Context) error {
		t.Error("early service restart")
		return nil
	}}
	if err := runtime.reconcile(t.Context()); err != nil || fixture.load(t) != before {
		t.Fatalf("broker changed authority before database commit: %v", err)
	}
	assertCurrent(before.ActiveRelease)
	commitTestRollbackDatabase(t, h, *result.Database)
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.rollbackDBPathForTest, []byte("different bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runtime.reconcile(t.Context()); err == nil || fixture.load(t) != before {
		t.Fatalf("broker admitted a different committed database: %v", err)
	}
	assertCurrent(before.ActiveRelease)
	if err := os.WriteFile(h.rollbackDBPathForTest, []byte(testRollbackDatabase), 0o600); err != nil {
		t.Fatal(err)
	}
	h.saveStateFn = func(diskState) error { return errors.New("simulated broker interruption before state publication") }
	if err := runtime.reconcile(t.Context()); err == nil {
		t.Fatal("publication fault was ignored")
	}
	assertCurrent(before.ActiveRelease)
	// Reconstruct the Broker after each interruption, retaining only its
	// filesystem authority. The last one sees the predecessor already linked.
	reopened := NewHost()
	reopened.ReleaseRoot, reopened.StatePath, reopened.Manifest = h.ReleaseRoot, h.StatePath, h.Manifest
	reopened.rollbackDBPathForTest, reopened.OwnerManifest = h.rollbackDBPathForTest, h.OwnerManifest
	runtime = nativeMaintenanceRuntime{host: reopened, restartBoth: func(context.Context) error { return errors.New("interrupted before restart enqueue") }}
	if err := runtime.reconcile(t.Context()); err == nil {
		t.Fatal("service enqueue fault was ignored")
	}
	assertCurrent(result.Database.TargetGeneration)
	if err := restorestate.Recover(reopened.rollbackDBPathForTest); err != nil {
		t.Fatal(err) // A legacy predecessor may already have opened its DB.
	}
	var restarts int
	runtime = nativeMaintenanceRuntime{host: reopened, restartBoth: func(context.Context) error { restarts++; return nil }}
	if err := runtime.reconcile(t.Context()); err != nil || restarts != 1 {
		t.Fatalf("committed handoff not completed on re-open: %d, %v", restarts, err)
	}
	if err := runtime.reconcile(t.Context()); err != nil || restarts != 1 {
		t.Fatalf("repeated restart was not idempotent: %d, %v", restarts, err)
	}
	state, err := reopened.loadState()
	if err != nil || state.ActiveSequence != fixture.applied.Sequence || state.MaxActivatedSequence != fixture.next.Sequence || state.MaxActivatedDigest != fixture.next.ManifestDigest {
		t.Fatalf("rollback lost the preserved activation high-water: %#v, %v", state, err)
	}
}

func TestDatabaseRollbackReleasesAbandonedIntentOnlyBeforeLiveMove(t *testing.T) {
	for _, phase := range []string{"lost-reply", restorestate.StateStaged, restorestate.StateLiveMovePending} {
		t.Run(phase, func(t *testing.T) {
			fixture := newRollbackBrokerFixture(t)
			h := fixture.host
			op := "update-operation:abandoned-handoff"
			fixture.stageAndPrepare(t, op, fixture.next)
			if _, err := fixture.activate(op, fixture.next); err != nil {
				t.Fatal(err)
			}
			before := fixture.load(t)
			result := stageTestDatabaseRollback(t, h, op, fixture.next)
			if result.Database == nil || result.RolledBack {
				t.Fatal("rollback did not reserve the bound database")
			}
			path := h.rollbackDBPathForTest
			lock, err := LockRollbackDatabase(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = lock.Close() })
			if phase != "lost-reply" {
				for name, data := range map[string]string{path: "current database", restorestate.StagingPath(path): testRollbackDatabase} {
					if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if err := restorestate.Begin(path, result.Database.Database.DatabaseDigest); err != nil {
					t.Fatal(err)
				}
				if phase == restorestate.StateLiveMovePending {
					if err := restorestate.Transition(path, restorestate.StateStaged, phase); err != nil {
						t.Fatal(err)
					}
				}
			}
			runtime := nativeMaintenanceRuntime{host: h}
			admit := runtime.handler(func(context.Context, broker.Request, broker.PeerIdentity) (any, error) { return true, nil })
			probe := broker.Request{Verb: broker.VerbUpdatePrepare}
			if err := runtime.reconcile(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := admit(t.Context(), probe, broker.PeerIdentity{}); err == nil {
				t.Fatal("live rollback reservation did not fence another update")
			}
			if err := lock.Close(); err != nil {
				t.Fatal(err)
			}
			if err := runtime.reconcile(t.Context()); err != nil || fixture.load(t) != before {
				t.Fatalf("abandonment changed release authority or high-water: %v", err)
			}
			if current, err := CurrentRollbackGeneration(h.ReleaseRoot); err != nil || current != before.ActiveRelease {
				t.Fatalf("abandonment changed the active executable: %s, %v", current, err)
			}
			if _, err := admit(t.Context(), probe, broker.PeerIdentity{}); (err == nil) != (phase != restorestate.StateLiveMovePending) {
				t.Fatalf("new update admission does not match the durable swap phase: %v", err)
			}
		})
	}
}
