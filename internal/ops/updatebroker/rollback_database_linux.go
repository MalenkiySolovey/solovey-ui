//go:build linux

package updatebroker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AviaryDevs/solovey-backend/storage/restorestate"
	"github.com/AviaryDevs/solovey-ui/internal/ops/executableobject"
	broker "github.com/AviaryDevs/solovey-ui/internal/ops/privilegedbroker"
	"golang.org/x/sys/unix"
)

// This record belongs to the Root Update owner, not the Panel. Keep it out of
// update-state.json: the predecessor's strict decoder must still read that file.
type databaseRollbackIntent struct {
	Handoff RollbackHandoffV1 `json:"handoff"`
	Before  diskState         `json:"before"`
	After   diskState         `json:"after"`
	UID     uint32            `json:"uid"`
}

func (h *Host) databaseRollbackPath() string { return h.StatePath + ".database-rollback" }

func (h *Host) loadDatabaseRollback() (databaseRollbackIntent, error) {
	var intent databaseRollbackIntent
	f, err := os.OpenFile(h.databaseRollbackPath(), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return intent, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() > 132<<10 {
		return intent, errMaintenanceRecovery
	}
	raw, err := io.ReadAll(io.LimitReader(f, 132<<10+1))
	if err != nil || len(raw) > 132<<10 || decodeStrict(raw, &intent) != nil || intent.Handoff.Validate() != nil ||
		validateDiskState(intent.Before) != nil || validateDiskState(intent.After) != nil ||
		intent.Before.ActiveRelease != intent.Handoff.SourceGeneration || intent.After.ActiveRelease != intent.Handoff.TargetGeneration ||
		intent.Before.ActiveDigest != intent.Handoff.ManifestDigest || intent.Before.MaxActivatedSequence != intent.After.MaxActivatedSequence ||
		intent.Before.MaxActivatedDigest != intent.After.MaxActivatedDigest {
		return databaseRollbackIntent{}, errMaintenanceRecovery
	}
	return intent, nil
}

func (h *Host) persistDatabaseRollback(intent databaseRollbackIntent) error {
	raw, err := json.Marshal(intent)
	if err != nil || len(raw) > 132<<10 {
		return errMaintenanceRecovery
	}
	return publishUpdateAuthority(h.atomicOps, h.databaseRollbackPath(), raw, 0o600, 0, 0, func() error {
		found, err := h.loadDatabaseRollback()
		if err != nil || found != intent {
			return errMaintenanceRecovery
		}
		return nil
	})
}

func (h *Host) coordinateDatabaseRollback(ctx context.Context, operationID string, request RollbackRequestV1, peer broker.PeerIdentity) (any, error) {
	refusal := broker.Failure(broker.CodeRecoveryRequired, "ordinary rollback handoff could not be bound")
	if peer.PID <= 0 || !validDigest(request.Database.BackupDigest) || !validDigest(request.Database.DatabaseDigest) {
		return nil, refusal
	}
	before, err := h.loadState()
	if err != nil || before.ProviderMaintenance.OperationID == operationID ||
		before.ProviderMaintenance != (providerMaintenanceState{}) && before.OrdinaryUpdate == (OrdinaryUpdateV1{}) {
		return nil, refusal
	}
	current, err := CurrentRollbackGeneration(h.ReleaseRoot)
	if err != nil || current != before.ActiveRelease || peer.Executable != filepath.Join(h.ReleaseRoot, current, "solovey-ui") {
		return nil, refusal
	}
	prepared := before.preparedRollbackMatches(operationID, request.Release.ManifestDigest, request.RollbackRef)
	name, sequence, digest, local := before.RollbackRelease, before.RollbackSequence, before.RollbackDigest, before.RollbackLocalCheckpoint
	if prepared && before.hasBoundPreparedRollback() {
		name, sequence, digest, local = before.PreparedRollbackRelease, before.PreparedRollbackSequence, before.PreparedRollbackDigest, before.PreparedRollbackLocalCheckpoint
	} else if !before.rollbackMatches(operationID, request.Release.ManifestDigest, request.RollbackRef) {
		return nil, refusal
	}
	storedName, stored, err := h.resolveReleaseGeneration(request.Release)
	if err != nil || !h.localCheckpointMatches(name, local) {
		return nil, refusal
	}
	after, err := h.restoredRollbackState(before, operationID, prepared, name, sequence, digest, local)
	if err != nil {
		return nil, refusal
	}
	if name == current && storedName != current && prepared {
		// Prepare never put another executable in service. Keep the live DB,
		// verification, and predecessor rollback authority unchanged.
		after.VerifiedSequence, after.VerifiedDigest = before.VerifiedSequence, before.VerifiedDigest
		if h.persistState(after) != nil {
			return nil, refusal
		}
		return RollbackResultV1{ProviderRevision: ProviderRevision, RolledBack: true, ManagementReady: true,
			ActiveSequence: after.ActiveSequence, ActiveDigest: after.ActiveDigest}, nil
	}
	if name == current || current != storedName || before.ActiveSequence != stored.Sequence || before.ActiveDigest != stored.ManifestDigest ||
		verifyPreparedProvider(filepath.Join(h.ReleaseRoot, current), stored) != nil {
		return nil, refusal
	}
	if h.maintenance != nil && (h.maintenance.control == nil || h.maintenance.control.Ready(ctx) != nil) {
		return nil, refusal
	}
	target, err := h.rollbackExecutable(name)
	if err != nil {
		return nil, refusal
	}
	witness := RollbackHandoffV1{OperationID: operationID, ManifestDigest: stored.ManifestDigest, ArtifactDigest: stored.ArtifactSetDigest,
		Database: *request.Database, SourceGeneration: current, TargetGeneration: name, TargetExecutable: target}
	intent, err := h.loadDatabaseRollback()
	if err == nil {
		if intent.UID != peer.UID || intent.Before != before || intent.Handoff.OperationID != operationID ||
			intent.Handoff.Database.BackupDigest != witness.Database.BackupDigest || intent.Handoff.ArtifactDigest != witness.ArtifactDigest ||
			intent.Handoff.TargetExecutable != witness.TargetExecutable {
			return nil, refusal
		}
		if intent.Handoff != witness {
			// A reply lost before the SQLite journal was created is retryable.
			// Once the swap has a journal it owns its exact prepared bytes.
			if _, err := h.readDatabaseRollbackMarker(intent.UID); !errors.Is(err, os.ErrNotExist) {
				return nil, refusal
			}
			intent.Handoff = witness
		}
	} else if errors.Is(err, os.ErrNotExist) {
		intent = databaseRollbackIntent{Handoff: witness, Before: before, After: after, UID: peer.UID}
	} else {
		return nil, refusal
	}
	// Republish on an identical retry too: the first rename might have been
	// visible without a successful directory fsync.
	if err := h.persistDatabaseRollback(intent); err != nil {
		return nil, refusal
	}
	return RollbackResultV1{ProviderRevision: ProviderRevision, Database: &intent.Handoff, ManagementReady: true,
		ActiveSequence: intent.After.ActiveSequence, ActiveDigest: intent.After.ActiveDigest}, nil
}

func (h *Host) rollbackExecutable(generation string) (string, error) {
	root := filepath.Join(h.ReleaseRoot, generation)
	if _, err := releaseBinaryProfile(root); err != nil || h.verifyReleaseExecutables(root) != nil {
		return "", errMaintenanceRecovery
	}
	object, err := executableobject.Open(filepath.Join(root, "solovey-ui"), sharedBrokerPolicy())
	if err != nil {
		return "", err
	}
	digest := object.Identity().Digest
	return digest, errors.Join(object.Revalidate(), object.Close())
}

func (runtime *nativeMaintenanceRuntime) finishDatabaseRollback(ctx context.Context, intent databaseRollbackIntent) error {
	h := runtime.host
	current, err := CurrentRollbackGeneration(h.ReleaseRoot)
	if err != nil {
		return err
	}
	state, err := h.loadState()
	if err != nil {
		return err
	}
	if current == intent.Handoff.SourceGeneration {
		if state != intent.Before && state != intent.After {
			return errMaintenanceRecovery
		}
		committed, err := h.rollbackDatabaseCommitted(intent)
		if err != nil {
			return err
		}
		if !committed {
			if state != intent.Before {
				return errMaintenanceRecovery
			}
			return h.clearUnstartedDatabaseRollback(intent)
		}
		target, err := h.rollbackExecutable(intent.Handoff.TargetGeneration)
		if err != nil || target != intent.Handoff.TargetExecutable ||
			!h.localCheckpointMatches(intent.After.ActiveRelease, intent.After.ActiveLocalCheckpoint) {
			return errMaintenanceRecovery
		}
		root := filepath.Join(h.ReleaseRoot, intent.After.ActiveRelease)
		profile, err := releaseBinaryProfile(root)
		if err != nil || h.OwnerManifest == nil || h.OwnerManifest(ctx, root, profile, filepath.Join(h.ReleaseRoot, current)) != nil ||
			h.rewriteClientManifest(root) != nil || h.persistState(intent.After) != nil {
			return errMaintenanceRecovery
		}
		// Last durable publication: a restarted predecessor now needs only
		// its original state format and the original SQLite restore journal.
		if err := h.activateLink(intent.After.ActiveRelease); err != nil {
			return err
		}
	} else if current == intent.Handoff.TargetGeneration {
		if state.ActiveRelease != current || state.ActiveDigest != intent.After.ActiveDigest ||
			state.MaxActivatedSequence < intent.After.MaxActivatedSequence {
			return errMaintenanceRecovery
		}
		// Also covers a rename-visible failure of activateLink's fsync.
		if err := syncDirectory(h.ReleaseRoot); err != nil {
			return err
		}
	} else {
		// An older predecessor can leave the private intent behind if the
		// Broker dies after the switch. A newer signed generation supersedes it.
		if current != state.ActiveRelease || state.MaxActivatedSequence <= intent.After.MaxActivatedSequence {
			return errMaintenanceRecovery
		}
		return h.clearDatabaseRollback()
	}
	if runtime.restartBoth == nil || runtime.restartBoth(ctx) != nil {
		return errMaintenanceRecovery
	}
	return h.clearDatabaseRollback()
}

func (h *Host) clearDatabaseRollback() error {
	if err := os.Remove(h.databaseRollbackPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncDirectory(filepath.Dir(h.StatePath))
}

func (h *Host) clearUnstartedDatabaseRollback(intent databaseRollbackIntent) error {
	path := h.rollbackDBPath(intent.UID)
	dir, err := tryLockRollbackDatabase(path)
	if err != nil || dir == nil {
		return err // The Panel may still be about to publish its journal.
	}
	defer dir.Close()
	// Re-read under the lock: a Panel which lost its process after the live
	// move became durable must resume the swap, not lose the broker handoff.
	marker, err := readRollbackMarkerAt(dir, path, intent.UID)
	if errors.Is(err, os.ErrNotExist) || err == nil && marker.State == restorestate.StateStaged {
		return h.clearDatabaseRollback()
	}
	return err
}

// LockRollbackDatabase holds the existing database directory across the
// Panel's prepare/commit/error cleanup. The broker can discard a pre-swap
// intent when no owner holds this inode, without a timeout or another file.
func LockRollbackDatabase(ctx context.Context, path string) (*os.File, error) {
	for ctx.Err() == nil {
		dir, err := tryLockRollbackDatabase(path)
		if err != nil || dir != nil {
			return dir, err
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	return nil, ctx.Err()
}

func tryLockRollbackDatabase(path string) (*os.File, error) {
	dir, err := openRollbackDBDirectory(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = dir.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, nil
		}
		return nil, err
	}
	return dir, nil
}

func (h *Host) rollbackDBPath(uid uint32) string {
	if h.rollbackDBPathForTest != "" {
		return h.rollbackDBPathForTest
	}
	return NativeRollbackDatabasePath(uid == 0)
}

func (h *Host) readDatabaseRollbackMarker(uid uint32) (restorestate.Marker, error) {
	path := h.rollbackDBPath(uid)
	dir, err := openRollbackDBDirectory(filepath.Dir(path))
	if err != nil {
		return restorestate.Marker{}, err
	}
	defer dir.Close()
	return readRollbackMarkerAt(dir, path, uid)
}

func readRollbackMarkerAt(dir *os.File, path string, uid uint32) (restorestate.Marker, error) {
	f, err := openRollbackDBFile(dir, filepath.Base(restorestate.MarkerPath(path)), uid, restorestate.MaxMarkerBytes)
	if err != nil {
		return restorestate.Marker{}, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, restorestate.MaxMarkerBytes+1))
	if err != nil {
		return restorestate.Marker{}, err
	}
	return DecodeRollbackMarker(raw)
}

func (h *Host) rollbackDatabaseCommitted(intent databaseRollbackIntent) (bool, error) {
	path := h.rollbackDBPath(intent.UID)
	dir, err := openRollbackDBDirectory(filepath.Dir(path))
	if err != nil {
		return false, err
	}
	defer dir.Close()
	marker, err := readRollbackMarkerAt(dir, path, intent.UID)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || marker.CandidateDigest != intent.Handoff.Database.DatabaseDigest {
		return false, errMaintenanceRecovery
	}
	if marker.State != restorestate.StateCommitted {
		return false, nil
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		var info unix.Stat_t
		if err := unix.Fstatat(int(dir.Fd()), filepath.Base(path)+suffix, &info, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
			return false, errMaintenanceRecovery
		}
	}
	f, err := openRollbackDBFile(dir, filepath.Base(path), intent.UID, restorestate.MaxCandidateDigestBytes)
	if err != nil {
		return false, err
	}
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, restorestate.MaxCandidateDigestBytes+1))
	if err != nil || n <= 0 || n > restorestate.MaxCandidateDigestBytes || hex.EncodeToString(hash.Sum(nil)) != marker.CandidateDigest {
		return false, errMaintenanceRecovery
	}
	// Do not publish a binary on evidence of a merely rename-visible marker.
	if err := errors.Join(f.Sync(), dir.Sync()); err != nil {
		return false, err
	}
	return true, nil
}

// All names are fixed by deployment, never received from the Panel. Descend
// without symlinks, do not block on special files, and bind to the attested UID.
func openRollbackDBDirectory(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errMaintenanceRecovery
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		_ = unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), path), nil
}

func openRollbackDBFile(dir *os.File, name string, uid uint32, limit int64) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil || info.Mode&unix.S_IFMT != unix.S_IFREG ||
		info.Mode&0o077 != 0 || info.Uid != uid || info.Nlink != 1 || info.Size <= 0 || info.Size > limit {
		_ = unix.Close(fd)
		return nil, errMaintenanceRecovery
	}
	return os.NewFile(uintptr(fd), name), nil
}
