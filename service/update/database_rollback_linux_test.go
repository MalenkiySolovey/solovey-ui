//go:build linux

package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AviaryDevs/solovey-backend/storage/model"
	"github.com/AviaryDevs/solovey-backend/storage/restorestate"
	configstorage "github.com/AviaryDevs/solovey-ui/config/storage"
	backupdb "github.com/AviaryDevs/solovey-ui/database/backup"
	dbsqlite "github.com/AviaryDevs/solovey-ui/database/sqlite"
	contract "github.com/AviaryDevs/solovey-ui/internal/ops/updatebroker"
	"github.com/AviaryDevs/solovey-ui/internal/release"
	"gorm.io/gorm"
)

func TestRollbackExactDatabaseRollbackRestoresLogicalGenerationBeforeRebind(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SUI_DB_FOLDER", dir)
	if err := dbsqlite.Close(); err != nil {
		t.Fatal(err)
	}
	if err := dbsqlite.Init(configstorage.GetDBPath()); err != nil {
		if strings.Contains(err.Error(), "go-sqlite3 requires cgo") {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = dbsqlite.Close()
	})
	const markerKey = "rollback-logical-generation"
	const predecessorVersion = "2026.4.0"
	if err := dbsqlite.DB().Create(&model.Setting{Key: markerKey, Value: "A"}).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Unix()
	operation := model.UpdateOperation{OperationID: "update-operation:rollback-e2e", IdempotencyKey: "idempotency:rollback-e2e", State: string(StatePreflighting),
		Channel: string(release.ChannelMain), Sequence: 2, ReleaseID: "solovey-ui-main-rollback", Version: "2026.4.0",
		ManifestDigest: rollbackDigest("release"), ArtifactSetDigest: rollbackDigest("artifacts"), Platform: "linux", Arch: "amd64", BinaryProfile: "full",
		DeploymentRevision: rollbackDigest("deployment"), BrokerCapability: "broker-capabilities-1.3", MigrationSetDigest: rollbackDigest("migration"),
		RestartClass: "stack", RebootClass: "operator-advisory", RollbackClass: "automatic", BytesTotal: 1, Revision: 5, CreatedAt: now, UpdatedAt: now}
	if err := dbsqlite.DB().Create(&operation).Error; err != nil {
		t.Fatal(err)
	}
	if err := dbsqlite.DB().Model(&model.Setting{}).Where("key = ?", "version").Update("value", predecessorVersion).Error; err != nil {
		t.Fatal(err)
	}

	backupPath, cleanup, err := backupdb.PrepareExportContext(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	input, err := os.Open(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	rehearsal, err := backupdb.Rehearse(context.Background(), input)
	_ = input.Close()
	if err != nil || !rehearsal.Possible {
		t.Fatalf("rehearsal=%#v err=%v", rehearsal, err)
	}
	provider := &BrokerProvider{Root: filepath.Join(dir, "update-cache"), backupOps: productionUpdateBackupOps}
	operation.BackupRef = rehearsal.BackupDigest
	if _, err := provider.publishDatabaseBackup(context.Background(), operation, backupPath, rehearsal); err != nil {
		t.Fatal(err)
	}
	if err := dbsqlite.DB().Model(&model.Setting{}).Where("key = ?", markerKey).Update("value", "B").Error; err != nil {
		t.Fatal(err)
	}
	if err := dbsqlite.DB().Model(&model.Setting{}).Where("key = ?", "version").Update("value", "2026.5.0").Error; err != nil {
		t.Fatal(err)
	}
	operation.State, operation.Revision = string(StateRollingBack), 10

	rollbackPath := filepath.Join(provider.Root, operation.OperationID, "database-rollback.db")
	rollbackFile, err := os.Open(rollbackPath)
	if err != nil {
		t.Fatal(err)
	}
	path := configstorage.GetDBPath()
	candidate, err := backupdb.StageSignedRollback(t.Context(), path, rollbackFile, operation.BackupRef, func(db *gorm.DB) error {
		repo := Repository{DB: func() *gorm.DB { return db }}
		_, err := repo.rebindRestoredRollback(t.Context(), operation, "rollback_exact_database_rollback")
		return err
	})
	_ = rollbackFile.Close()
	if err != nil || !dbsqlite.IsOpen() {
		t.Fatalf("candidate=%#v err=%v", candidate, err)
	}
	defer candidate.Close()
	if _, err := os.Stat(restorestate.MarkerPath(path)); !os.IsNotExist(err) {
		t.Fatalf("unapproved projection created a restore marker: %v", err)
	}
	handoff := contract.RollbackHandoffV1{OperationID: operation.OperationID, ManifestDigest: operation.ManifestDigest,
		ArtifactDigest: operation.ArtifactSetDigest, Database: contract.RollbackDatabaseV1{BackupDigest: operation.BackupRef, DatabaseDigest: candidate.DatabaseDigest},
		SourceGeneration: "00000000000000000002-2222222222222222", TargetGeneration: "installer-1111111111111111", TargetExecutable: rollbackDigest("prior")}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := candidate.Commit(canceled, handoff); !errors.Is(err, context.Canceled) || !dbsqlite.IsOpen() {
		t.Fatalf("canceled handoff retired the live database: %v", err)
	}
	if _, err := os.Stat(restorestate.MarkerPath(path)); !os.IsNotExist(err) {
		t.Fatalf("canceled handoff created a restore marker: %v", err)
	}
	if err := candidate.Commit(t.Context(), handoff); !errors.Is(err, backupdb.ErrSignedRollbackRestart) {
		t.Fatalf("expected a closed, committed database and replacement signal: %v", err)
	}
	select {
	case <-backupdb.SignedRollbackRestart():
	default:
		t.Fatal("process replacement was not requested")
	}
	if dbsqlite.IsOpen() {
		t.Fatal("retiring binary could still open the restored database")
	}
	raw, err := os.ReadFile(restorestate.MarkerPath(path))
	if err != nil {
		t.Fatal(err)
	}
	marker, err := contract.DecodeRollbackMarker(raw)
	if err != nil || marker.State != restorestate.StateCommitted || marker.CandidateDigest != candidate.DatabaseDigest {
		t.Fatalf("rollback journal not committed: %#v, %v", marker, err)
	}
	if err := restorestate.Recover(path); err != nil {
		t.Fatal(err)
	}
	read, err := dbsqlite.OpenReadOnly(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := read.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for key, expected := range map[string]string{markerKey: "A", "version": predecessorVersion} {
		var setting model.Setting
		if err := read.Where("key = ?", key).First(&setting).Error; err != nil || setting.Value != expected {
			t.Fatalf("logical database %s=%#v err=%v", key, setting, err)
		}
	}
	var stored model.UpdateOperation
	if err := read.Where("operation_id = ?", operation.OperationID).First(&stored).Error; err != nil ||
		State(stored.State) != StateRolledBack || stored.RestoredUntrusted || stored.Revision != 11 || !stored.CleanupPending {
		t.Fatalf("stored rollback=%#v err=%v", stored, err)
	}
}

func rollbackDigest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
