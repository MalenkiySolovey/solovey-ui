package backup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/AviaryDevs/solovey-backend/storage/restorestate"
	contract "github.com/AviaryDevs/solovey-ui/internal/ops/updatebroker"
)

func TestSignedRollbackResumesEachClosedDatabaseSwap(t *testing.T) {
	for _, point := range []string{"before live move", "after live move", "after candidate install", "after database commit"} {
		t.Run(point, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "solovey-ui.db")
			fallback, stage := restorestate.FallbackPath(path), restorestate.StagingPath(path)
			for path, content := range map[string]string{path: "retiring database", stage: "predecessor database"} {
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			digest, err := rollbackFileDigest(stage, true)
			if err != nil {
				t.Fatal(err)
			}
			proof := contract.RollbackHandoffV1{OperationID: "update-operation:rollback-crash", ManifestDigest: digest, ArtifactDigest: digest,
				Database: contract.RollbackDatabaseV1{BackupDigest: digest, DatabaseDigest: digest}, SourceGeneration: "00000000000000000002-2222222222222222",
				TargetGeneration: "installer-1111111111111111", TargetExecutable: digest}
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			check(publishPanelRollback(path, proof))
			check(restorestate.Begin(path, digest))
			if _, pending, err := pendingSignedRollback(path); pending || err != nil {
				t.Fatalf("staged-only candidate must still use normal restore cleanup: %v", err)
			}
			check(syncRollbackFile(path))
			check(advanceRollbackSwap(path, restorestate.StateStaged, restorestate.StateLiveMovePending))
			if point != "before live move" {
				check(os.Rename(path, fallback))
			}
			if point == "after candidate install" || point == "after database commit" {
				check(advanceRollbackSwap(path, restorestate.StateLiveMovePending, restorestate.StateCandidatePending))
				check(os.Rename(stage, path))
			}
			if point == "after database commit" {
				check(restorestate.MarkCommitted(path))
			}
			found, pending, err := pendingSignedRollback(path)
			if err != nil || !pending || found != proof {
				t.Fatalf("handoff not recovered from disk: %#v, %v", found, err)
			}
			check(finishRollbackSwap(path, found))
			check(finishRollbackSwap(path, found))
			if got, err := os.ReadFile(fallback); err != nil || string(got) != "retiring database" {
				t.Fatalf("fallback lost before the predecessor started: %v", err)
			}
			check(restorestate.Recover(path))
			if got, err := os.ReadFile(path); err != nil || string(got) != "predecessor database" {
				t.Fatalf("legacy restore recovery changed the final database: %v", err)
			}
			if _, err := os.Stat(fallback); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("committed fallback not released: %v", err)
			}
		})
	}
}
