package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"time"

	canonical "github.com/AviaryDevs/solovey-backend/storage/backup"
	"github.com/AviaryDevs/solovey-backend/storage/restorestate"
	storesqlite "github.com/AviaryDevs/solovey-backend/storage/sqlite"
	dbsqlite "github.com/AviaryDevs/solovey-ui/database/sqlite"
	broker "github.com/AviaryDevs/solovey-ui/internal/ops/privilegedbroker"
	contract "github.com/AviaryDevs/solovey-ui/internal/ops/updatebroker"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var ErrSignedRollbackRestart = errors.New("signed database rollback requires process replacement")

// Only emitted after the SQLite lifetime has closed or after an ambiguous
// close. The normal systemd restart, never a reload, owns process replacement.
var signedRollbackRestart = make(chan struct{}, 1)

func SignedRollbackRestart() <-chan struct{} { return signedRollbackRestart }

type SignedRollbackCandidate struct {
	DatabaseDigest string
	path           string
	owner          *storesqlite.Maintenance
	lock           *os.File
	wroteStage     bool
	journalled     bool
}

// Stage an already rehearsed, content-addressed update checkpoint. Unlike
// importing a user backup, the retiring binary must not migrate or initialize
// this file. Only its operation result and manifest-bound file owners are
// projected into the predecessor's schema before SQLite and fsync close it.
func StageSignedRollback(ctx context.Context, dbPath string, source io.Reader, backupDigest string,
	rebind func(*gorm.DB) error) (*SignedRollbackCandidate, error) {
	owner, err := storesqlite.BeginMaintenance(ctx)
	if err != nil {
		return nil, err
	}
	candidate := &SignedRollbackCandidate{path: dbPath, owner: owner}
	ok := false
	defer func() {
		if !ok {
			candidate.Close()
		}
	}()
	candidate.lock, err = contract.LockRollbackDatabase(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	ctx = owner.Context(ctx)
	if err := restorestate.EnsureIdle(dbPath); err != nil {
		return nil, err
	}
	stage := restorestate.StagingPath(dbPath)
	f, err := os.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	candidate.wroteStage = true
	hash := sha256.New()
	n, err := copyContext(ctx, io.MultiWriter(f, hash), io.LimitReader(source, MaxRestoreBytes+1))
	closeErr := f.Close()
	if err != nil || closeErr != nil || n <= 0 || n > MaxRestoreBytes || hex.EncodeToString(hash.Sum(nil)) != backupDigest {
		return nil, errors.Join(err, closeErr, errors.New("signed rollback backup changed"))
	}
	if err := projectSignedRollback(ctx, stage, rebind); err != nil {
		return nil, err
	}
	digest, err := rollbackFileDigest(stage, true)
	if err != nil {
		return nil, err
	}
	candidate.DatabaseDigest = digest
	ok = true
	return candidate, nil
}

func (c *SignedRollbackCandidate) Close() {
	if c.wroteStage && !c.journalled {
		canonical.CleanupStagedFile(restorestate.StagingPath(c.path))
	}
	if c.lock != nil {
		_ = c.lock.Close()
	}
	c.owner.End()
}

func projectSignedRollback(ctx context.Context, path string, rebind func(*gorm.DB) error) (err error) {
	if rebind == nil {
		return errors.New("signed rollback operation owner is unavailable")
	}
	dsn, err := url.Parse(sqliteReadOnlyDSN(path))
	if err != nil {
		return err
	}
	query := dsn.Query()
	query.Set("mode", "rw")
	query.Set("_journal_mode", "DELETE")
	query.Set("_synchronous", "FULL")
	query.Set("_foreign_keys", "on")
	dsn.RawQuery = query.Encode()
	db, err := gorm.Open(sqlite.Open(dsn.String()), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	sqlDB.SetMaxOpenConns(1)
	defer func() { err = errors.Join(err, sqlDB.Close()) }()
	db = db.WithContext(ctx)
	manifest, err := LoadAndVerifyManifest(ctx, db)
	if err != nil {
		return err
	}
	if err := restoreOwnerFiles(ctx, db, manifest.Files, true); err != nil {
		return err
	}
	if err := rebind(db); err != nil {
		return err
	}
	var integrity string
	var foreignKeys int64
	if err := db.Raw("PRAGMA integrity_check").Scan(&integrity).Error; err != nil || integrity != "ok" {
		return errors.Join(err, errors.New("signed rollback SQLite integrity check failed"))
	}
	if err := db.Raw("SELECT COUNT(*) FROM pragma_foreign_key_check").Scan(&foreignKeys).Error; err != nil || foreignKeys != 0 {
		return errors.Join(err, errors.New("signed rollback SQLite foreign-key check failed"))
	}
	return nil
}

func (c *SignedRollbackCandidate) Commit(ctx context.Context, handoff contract.RollbackHandoffV1) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := handoff.Validate(); err != nil || c.DatabaseDigest != handoff.Database.DatabaseDigest {
		return errors.New("signed rollback handoff changed")
	}
	dbPath := c.path
	if err := publishPanelRollback(dbPath, handoff); err != nil {
		return err
	}
	if err := restorestate.Begin(dbPath, c.DatabaseDigest); err != nil {
		return err
	}
	c.journalled = true
	if err := syncRollbackParent(dbPath); err != nil {
		return errors.Join(err, restorestate.Recover(dbPath), syncRollbackParent(dbPath))
	}
	ctx = c.owner.Context(ctx)
	if err := dbsqlite.CloseForFileSwap(ctx); err != nil && storesqlite.IsOpen() {
		return errors.Join(err, restorestate.Recover(dbPath), syncRollbackParent(dbPath))
	} else if err != nil {
		notifySignedRollbackRestart()
		return ErrSignedRollbackRestart
	}
	defer notifySignedRollbackRestart()
	// No request cancellation can return an opened SQLite generation after
	// this point. The journal, not the HTTP or broker reply, drives recovery.
	if err := syncRollbackFile(dbPath); err != nil {
		return errors.Join(ErrSignedRollbackRestart, err)
	}
	if err := advanceRollbackSwap(dbPath, restorestate.StateStaged, restorestate.StateLiveMovePending); err != nil {
		return errors.Join(ErrSignedRollbackRestart, err)
	}
	return errors.Join(ErrSignedRollbackRestart, finishRollbackSwap(dbPath, handoff))
}

func notifySignedRollbackRestart() {
	select {
	case signedRollbackRestart <- struct{}{}:
	default:
	}
}

// ResumeSignedRollback runs before an app opens or migrates SQLite. An older
// predecessor can start without it: it only runs after the broker changes the
// release pointer and understands the original committed restore journal.
func ResumeSignedRollback(dbPath string) error {
	if runtime.GOOS != "linux" || dbPath != contract.NativeRollbackDatabasePath(os.Geteuid() == 0) {
		return nil
	}
	handoff, pending, err := pendingSignedRollback(dbPath)
	if err != nil || !pending {
		return err
	}
	self, err := os.Readlink("/proc/self/exe")
	if err != nil {
		return err
	}
	if self == filepath.Join(contract.NativeReleaseRoot, handoff.TargetGeneration, "solovey-ui") {
		return nil
	}
	if self != filepath.Join(contract.NativeReleaseRoot, handoff.SourceGeneration, "solovey-ui") {
		return errors.New("signed rollback startup generation changed")
	}
	if err := finishRollbackSwap(dbPath, handoff); err != nil {
		return err
	}
	// Hold the restarting service outside SQLite until the broker switches
	// current. Observing the existing native socket also starts an idle broker
	// after reboot. The normal service deadlines and stop policy are unchanged.
	client := broker.NewClient(broker.RolePanel)
	for {
		generation, err := contract.CurrentRollbackGeneration(contract.NativeReleaseRoot)
		if err == nil && generation == handoff.TargetGeneration {
			return ErrSignedRollbackRestart
		}
		if err != nil || generation != handoff.SourceGeneration {
			return errors.New("signed rollback current generation changed")
		}
		var observed contract.ObservationV1
		_, _ = client.Invoke(context.Background(), broker.Call{Verb: broker.VerbUpdateObserve, OperationID: "signed-rollback-startup",
			Timeout: time.Second, Payload: contract.EmptyV1{}}, &observed)
		time.Sleep(time.Second)
	}
}

func pendingSignedRollback(dbPath string) (contract.RollbackHandoffV1, bool, error) {
	marker, err := readPanelRollbackMarker(dbPath)
	if errors.Is(err, os.ErrNotExist) || err == nil && marker.State == restorestate.StateStaged {
		return contract.RollbackHandoffV1{}, false, nil
	}
	if err != nil {
		return contract.RollbackHandoffV1{}, false, err
	}
	raw, err := readPanelRollbackRecord(contract.RollbackHandoffPath(dbPath), contract.RollbackHandoffLimit)
	if errors.Is(err, os.ErrNotExist) {
		return contract.RollbackHandoffV1{}, false, nil // Normal operator restore.
	}
	if err != nil {
		return contract.RollbackHandoffV1{}, false, err
	}
	handoff, err := contract.DecodeRollbackHandoff(raw)
	return handoff, err == nil && handoff.Database.DatabaseDigest == marker.CandidateDigest, err
}

// Resume the existing restore-state swap after the retiring SQLite pool has
// been durably drained. Never open either file during this part of recovery.
func finishRollbackSwap(path string, handoff contract.RollbackHandoffV1) error {
	marker, err := readPanelRollbackMarker(path)
	if err != nil || marker.CandidateDigest != handoff.Database.DatabaseDigest {
		return errors.Join(err, errors.New("signed rollback journal changed"))
	}
	stage, fallback := restorestate.StagingPath(path), restorestate.FallbackPath(path)
	if marker.State == restorestate.StateLiveMovePending {
		if digest, err := rollbackFileDigest(stage, false); err != nil || digest != marker.CandidateDigest {
			return errors.Join(err, errors.New("signed rollback staged bytes changed"))
		}
		if err := requireRollbackFile(fallback); errors.Is(err, os.ErrNotExist) {
			if err := os.Rename(path, fallback); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return errors.New("signed rollback has competing live and fallback files")
		}
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if err := os.Remove(path + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if err := syncRollbackParent(path); err != nil {
			return err
		}
		if err := advanceRollbackSwap(path, restorestate.StateLiveMovePending, restorestate.StateCandidatePending); err != nil {
			return err
		}
		marker.State = restorestate.StateCandidatePending
	}
	if marker.State == restorestate.StateCandidatePending {
		if err := requireRollbackFile(fallback); err != nil {
			return err
		}
		if err := requireRollbackFile(stage); err == nil {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				return errors.New("signed rollback candidate destination is occupied")
			}
			if err := os.Rename(stage, path); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if digest, err := rollbackFileDigest(path, true); err != nil || digest != marker.CandidateDigest {
			return errors.Join(err, errors.New("signed rollback installed bytes changed"))
		}
		if err := syncRollbackParent(path); err != nil {
			return err
		}
		if err := restorestate.MarkCommitted(path); err != nil {
			return err
		}
	} else if marker.State != restorestate.StateCommitted {
		return errors.New("signed rollback swap has not closed the live database")
	}
	return syncRollbackParent(path)
}

func advanceRollbackSwap(path, old, next string) error {
	if err := restorestate.Transition(path, old, next); err != nil {
		return err
	}
	return syncRollbackParent(path)
}

func syncRollbackParent(path string) error {
	return canonical.SyncRecoveryDirectory(filepath.Dir(path))
}

func openRollbackFile(path string, flush bool) (*os.File, error) {
	// Windows FlushFileBuffers requires a handle with write access.
	if flush && runtime.GOOS == "windows" {
		return os.OpenFile(path, os.O_RDWR, 0)
	}
	return os.Open(path)
}

func syncRollbackFile(path string) error {
	f, err := openRollbackFile(path, true)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func requireRollbackFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("invalid signed rollback file")
	}
	return nil
}

func rollbackFileDigest(path string, flush bool) (string, error) {
	if err := requireRollbackFile(path); err != nil {
		return "", err
	}
	f, err := openRollbackFile(path, flush)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, restorestate.MaxCandidateDigestBytes+1))
	if err != nil || n <= 0 || n > restorestate.MaxCandidateDigestBytes {
		return "", errors.Join(err, errors.New("invalid signed rollback database size"))
	}
	if flush {
		err = f.Sync()
	}
	return hex.EncodeToString(hash.Sum(nil)), err
}

func readPanelRollbackMarker(path string) (restorestate.Marker, error) {
	raw, err := readPanelRollbackRecord(restorestate.MarkerPath(path), restorestate.MaxMarkerBytes)
	if err != nil {
		return restorestate.Marker{}, err
	}
	return contract.DecodeRollbackMarker(raw)
}

func readPanelRollbackRecord(path string, limit int) ([]byte, error) {
	if err := requireRollbackFile(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, int64(limit)+1))
}

func publishPanelRollback(path string, handoff contract.RollbackHandoffV1) error {
	raw, err := json.Marshal(handoff)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".update-rollback-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(raw); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), contract.RollbackHandoffPath(path)); err != nil {
		return err
	}
	return syncRollbackParent(path)
}
