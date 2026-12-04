package updatebroker

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/AviaryDevs/solovey-backend/storage/restorestate"
)

// RollbackHandoffV1 is not authority to install an arbitrary file. The Panel
// attests these exact bytes with its existing SQLite swap journal. Only the
// broker can commit the executable generation bound to the same handoff.
type RollbackHandoffV1 struct {
	OperationID      string             `json:"operationId"`
	ManifestDigest   string             `json:"manifestDigest"`
	ArtifactDigest   string             `json:"artifactSetDigest"`
	Database         RollbackDatabaseV1 `json:"database"`
	SourceGeneration string             `json:"sourceGeneration"`
	TargetGeneration string             `json:"targetGeneration"`
	TargetExecutable string             `json:"targetExecutableDigest"`
}

var rollbackGeneration = regexp.MustCompile(`^(?:(?:[0-9]{20}|installer)-[a-f0-9]{16}|[0-9]{20}-[a-f0-9]{16}-[a-f0-9]{64})$`)

func (h RollbackHandoffV1) Validate() error {
	if !safeOperationID(h.OperationID) || !validDigest(h.ManifestDigest) || !validDigest(h.ArtifactDigest) ||
		!validDigest(h.Database.BackupDigest) || !validDigest(h.Database.DatabaseDigest) ||
		!rollbackGeneration.MatchString(h.SourceGeneration) || !rollbackGeneration.MatchString(h.TargetGeneration) ||
		h.SourceGeneration == h.TargetGeneration || !validDigest(h.TargetExecutable) {
		return errors.New("invalid update database handoff")
	}
	return nil
}

func RollbackHandoffPath(databasePath string) string { return databasePath + ".update-rollback.json" }

const RollbackHandoffLimit = 4096

func DecodeRollbackHandoff(data []byte) (RollbackHandoffV1, error) {
	var h RollbackHandoffV1
	err := decodeRollbackRecord(data, RollbackHandoffLimit, &h)
	return h, errors.Join(err, h.Validate())
}

// Read the same restore journal accepted by the predecessor. Its v1 shape is
// deliberately unchanged so an older binary can finish the committed swap.
func DecodeRollbackMarker(data []byte) (restorestate.Marker, error) {
	var marker restorestate.Marker
	if err := decodeRollbackRecord(data, restorestate.MaxMarkerBytes, &marker); err != nil {
		return marker, err
	}
	if marker.Schema != restorestate.SchemaV1 || !validDigest(marker.CandidateDigest) {
		return marker, errors.New("invalid rollback database marker")
	}
	switch marker.State {
	case restorestate.StateStaged, restorestate.StateLiveMovePending, restorestate.StateCandidatePending, restorestate.StateCommitted:
		return marker, nil
	default:
		return marker, errors.New("invalid rollback database state")
	}
}

func decodeRollbackRecord(data []byte, limit int, target any) error {
	if len(data) == 0 || len(data) > limit {
		return errors.New("invalid rollback record size")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(struct{})); err != io.EOF {
		return errors.New("invalid rollback record trailer")
	}
	return nil
}

const NativeReleaseRoot = "/usr/local/solovey-ui/releases"

func CurrentRollbackGeneration(root string) (string, error) {
	target, err := os.Readlink(filepath.Join(root, "current"))
	if err != nil {
		return "", err
	}
	if filepath.IsAbs(target) && filepath.Dir(target) == filepath.Clean(root) {
		target = filepath.Base(target)
	}
	if !rollbackGeneration.MatchString(target) {
		return "", errors.New("invalid installed release generation")
	}
	return target, nil
}

// NativeRollbackDatabasePath is fixed by the installed systemd profiles. A
// custom DB location cannot turn a typed Panel call into privileged file IO.
func NativeRollbackDatabasePath(legacyRoot bool) string {
	if legacyRoot {
		return filepath.FromSlash("/usr/local/solovey-ui/db/solovey-ui.db")
	}
	return filepath.FromSlash("/var/lib/solovey-ui/db/solovey-ui.db")
}
