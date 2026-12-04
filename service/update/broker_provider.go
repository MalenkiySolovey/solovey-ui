package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/AviaryDevs/solovey-backend/storage/model"
	configstorage "github.com/AviaryDevs/solovey-ui/config/storage"
	coreprovider "github.com/AviaryDevs/solovey-ui/core/provider"
	backupdb "github.com/AviaryDevs/solovey-ui/database/backup"
	broker "github.com/AviaryDevs/solovey-ui/internal/ops/privilegedbroker"
	contract "github.com/AviaryDevs/solovey-ui/internal/ops/updatebroker"
	"github.com/AviaryDevs/solovey-ui/internal/release"
	"gorm.io/gorm"
)

type BrokerProvider struct {
	Client                       *broker.Client
	Fetcher                      release.Fetcher
	Source                       release.Source
	Sources                      map[release.Channel]release.Source
	Root                         string
	backupOps                    updateBackupOps
	observeRollbackAuthority     func(context.Context, model.UpdateOperation) (contract.ObservationV1, error)
	configuration                CoreConfigurationOwner
	providerMaintenanceOperation string
}

var errRollbackBrokerReplyPending = errors.New("waiting for the bound rollback handoff")

func NewBrokerProvider(client *broker.Client, fetcher release.Fetcher, source release.Source) *BrokerProvider {
	if client == nil {
		client = broker.NewClient(broker.RolePanel)
	}
	return &BrokerProvider{Client: client, Fetcher: fetcher, Source: source,
		Sources: map[release.Channel]release.Source{release.ChannelMain: source, release.ChannelBeta: source},
		Root:    configstorage.CachePath("update-cache"), backupOps: productionUpdateBackupOps}
}

func (p *BrokerProvider) Capabilities(ctx context.Context) Capabilities {
	// "native" is the released presentation value for the self-managed broker
	// path. Lifecycle selection itself uses UpdateLifecycleSelfManaged.
	result := Capabilities{Mode: "native", Check: "AVAILABLE", Download: "UNAVAILABLE", Prepare: "UNAVAILABLE",
		Activate: "UNAVAILABLE", Rollback: "UNAVAILABLE", OSUpdates: "EXTERNAL_MANAGED", Reboot: "OPERATOR_ADVISORY",
		ReasonCodes: []string{"privileged_update_broker_unavailable"}}
	if p != nil && p.Client != nil && runtime.GOOS == "linux" {
		var observed broker.CapabilitiesV1
		_, err := p.Client.Invoke(ctx, broker.Call{Verb: broker.VerbCapabilities, OperationID: "update-capabilities",
			Timeout: 3 * time.Second, Payload: contract.EmptyV1{}}, &observed)
		if err == nil && containsUpdateVerbs(observed.Verbs) && len(observed.Unresolved) == 0 {
			result.Download, result.Prepare, result.Activate, result.Rollback = "AVAILABLE", "AVAILABLE", "AVAILABLE", "AVAILABLE"
			result.ReasonCodes = []string{}
		}
	}
	result.Revision = semanticDigest(result)
	return result
}

func (p *BrokerProvider) DownloadAndStage(ctx context.Context, operation model.UpdateOperation, verified release.Verified,
	artifacts []release.Artifact, progress func(int64)) error {
	if p == nil || p.Client == nil || runtime.GOOS != "linux" || len(artifacts) == 0 {
		return ErrProviderUnavailable
	}
	total := int64(0)
	for _, artifact := range artifacts {
		if artifact.Size <= 0 || total > release.MaxReleaseSetBytes-artifact.Size {
			return errors.New("release artifact total exceeds limit")
		}
		total += artifact.Size
	}
	operationRoot := filepath.Join(p.Root, operation.OperationID)
	if err := os.MkdirAll(operationRoot, 0o700); err != nil {
		return err
	}
	for _, artifact := range artifacts {
		if err := p.downloadAndStageArtifact(ctx, operation, verified, artifact, operationRoot, progress); err != nil {
			return err
		}
	}
	return nil
}

func (p *BrokerProvider) downloadAndStageArtifact(ctx context.Context, operation model.UpdateOperation, verified release.Verified,
	artifact release.Artifact, root string, progress func(int64)) error {
	identity, err := verified.ArtifactIdentity(artifact)
	if err != nil || identity.Owner != "panel" || identity.SourceRevision != operation.ManifestDigest ||
		identity.Version != operation.Version || identity.Platform != operation.Platform || identity.Arch != operation.Arch ||
		identity.Kind != "panel-"+operation.BinaryProfile {
		return errors.New("update artifact trust binding rejected")
	}
	brokerIdentity, err := releaseIdentity(operation, verified, []release.Artifact{artifact})
	if err != nil {
		return err
	}
	cacheName := artifact.Role + "-" + artifact.Name
	partial := filepath.Join(root, cacheName+".partial")
	complete := filepath.Join(root, cacheName)
	_ = os.Remove(partial)
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	source, ok := p.Sources[release.Channel(operation.Channel)]
	if !ok {
		_ = file.Close()
		_ = os.Remove(partial)
		return errors.New("release channel source is unavailable")
	}
	written, fetchErr := p.Fetcher.FetchArtifact(ctx, source, artifact, file)
	syncErr := file.Sync()
	closeErr := file.Close()
	if fetchErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(partial)
		return errors.Join(fetchErr, syncErr, closeErr)
	}
	if err := os.Rename(partial, complete); err != nil {
		_ = os.Remove(partial)
		return err
	}
	if progress != nil {
		progress(written)
	}
	input, err := os.Open(complete)
	if err != nil {
		return err
	}
	defer input.Close()
	buffer := make([]byte, contract.MaxChunkBytes)
	offset := int64(0)
	for {
		count, readErr := input.Read(buffer)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		if count == 0 {
			break
		}
		final := offset+int64(count) == artifact.Size
		request := contract.StageChunkRequestV1{Release: brokerIdentity,
			Artifact: artifactIdentity(artifact),
			Offset:   offset, Chunk: append([]byte(nil), buffer[:count]...), Final: final}
		var result contract.StageChunkResultV1
		if err := p.mutate(ctx, broker.VerbUpdateStage, operation, uint64(offset/int64(contract.MaxChunkBytes))+1, request, &result); err != nil {
			return err
		}
		offset += int64(count)
		if result.ProviderRevision != contract.ProviderRevision || result.AcceptedBytes != offset || result.Complete != final ||
			(final && result.ArtifactDigest != artifact.SHA256) {
			return ErrRevisionMismatch
		}
	}
	return nil
}

func (p *BrokerProvider) Preflight(ctx context.Context, operation model.UpdateOperation, verified release.Verified,
	artifacts []release.Artifact) (PreflightResult, error) {
	if p == nil || p.Client == nil || runtime.GOOS != "linux" {
		return PreflightResult{}, ErrProviderUnavailable
	}
	identity, err := releaseIdentity(operation, verified, artifacts)
	if err != nil {
		return PreflightResult{}, err
	}
	request := contract.PrepareRequestV1{Release: identity,
		ExpectedBrokerCapability: operation.BrokerCapability, ExpectedManagementRevision: operation.DeploymentRevision}
	if identity.CoreProvider.ID != "" {
		installed := coreprovider.Current()
		if !coreprovider.SourceIdentityVerified(installed) || installed.ID != identity.CoreProvider.ID {
			return PreflightResult{}, ErrCoreProviderMaintenance
		}
		request.InstalledProvider = installed.Source
	}
	backupRef, err := p.prepareDatabaseBackup(ctx, operation)
	if err != nil {
		return PreflightResult{}, err
	}
	var result contract.PrepareResultV1
	if err := p.mutate(ctx, broker.VerbUpdatePrepare, operation, 800_001, request, &result); err != nil {
		return PreflightResult{}, err
	}
	return PreflightResult{RollbackAvailable: result.ProviderRevision == contract.ProviderRevision && result.ManagementReady && result.RollbackAvailable &&
		validDigest(result.PreparedRef) && validDigest(result.RollbackRef), BackupRef: backupRef}, nil
}

func (p *BrokerProvider) CleanupTerminal(ctx context.Context, operation model.UpdateOperation) error {
	if p == nil || filepath.Base(filepath.Clean(p.Root)) != "update-cache" || !safeID(operation.OperationID, 96) {
		return errors.New("update cache root is invalid")
	}
	if p.Client != nil && runtime.GOOS == "linux" {
		var released contract.ReleaseStagingResultV1
		if err := p.mutate(ctx, broker.VerbUpdateRelease, operation, 900_001,
			contract.ReleaseStagingRequestV1{ManifestDigest: operation.ManifestDigest}, &released); err != nil {
			return err
		}
		if released.ProviderRevision != contract.ProviderRevision || !released.Released {
			return ErrRevisionMismatch
		}
	}
	root, err := filepath.Abs(p.Root)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	observation, err := p.observeLiveRollback(ctx, operation)
	if err != nil {
		return err
	}
	keep, err := liveRollbackOperation(observation)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == keep || !strings.HasPrefix(name, "update-operation:") || !safeID(name, 96) {
			continue
		}
		path := filepath.Join(root, name)
		relative, relErr := filepath.Rel(root, path)
		info, infoErr := os.Lstat(path)
		if relErr != nil || relative != name || infoErr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
		if err := p.backupFilesystem().syncDirectory(root); err != nil {
			return err
		}
	}
	return nil
}

func (p *BrokerProvider) observeLiveRollback(ctx context.Context, operation model.UpdateOperation) (contract.ObservationV1, error) {
	if p != nil && p.observeRollbackAuthority != nil {
		return p.observeRollbackAuthority(ctx, operation)
	}
	if p == nil || p.Client == nil || runtime.GOOS != "linux" {
		return contract.ObservationV1{}, ErrProviderUnavailable
	}
	var result contract.ObservationV1
	id := broker.Digest([]byte("update-cleanup-observe:" + operation.OperationID + ":" + operation.ManifestDigest))
	_, err := p.Client.Invoke(ctx, broker.Call{Verb: broker.VerbUpdateObserve, OperationID: "update-cleanup:" + id[:48],
		Timeout: 15 * time.Second, Payload: contract.EmptyV1{}}, &result)
	if err != nil {
		return contract.ObservationV1{}, ErrProviderUnavailable
	}
	return result, nil
}

func liveRollbackOperation(result contract.ObservationV1) (string, error) {
	if result.ProviderRevision != contract.ProviderRevision || !result.ManagementReady {
		return "", ErrRecoveryRequired
	}
	if !result.RollbackAvailable {
		return "", nil
	}
	if !safeID(result.RollbackOperationID, 96) || !strings.HasPrefix(result.RollbackOperationID, "update-operation:") ||
		!validDigest(result.RollbackManifestDigest) || !contract.ValidRollbackTarget(result.RollbackTargetSequence, result.RollbackTargetDigest, result.RollbackTargetLocalCheckpoint) ||
		result.RollbackRef != contract.SemanticReference("rollback", result.RollbackOperationID, result.RollbackManifestDigest) {
		return "", ErrRecoveryRequired
	}
	return result.RollbackOperationID, nil
}

func (p *BrokerProvider) prepareDatabaseBackup(ctx context.Context, operation model.UpdateOperation) (string, error) {
	if p == nil || !safeID(operation.OperationID, 96) {
		return "", ErrProviderUnavailable
	}
	path, cleanup, err := backupdb.PrepareExportContext(ctx, "")
	if err != nil {
		return "", err
	}
	defer cleanup()
	input, err := os.Open(path) // #nosec G304 -- generated bounded backup path.
	if err != nil {
		return "", err
	}
	rehearsal, err := backupdb.Rehearse(ctx, input)
	if closeErr := input.Close(); err == nil {
		err = closeErr
	}
	if err != nil || !rehearsal.Possible || !validDigest(rehearsal.BackupDigest) || rehearsal.BackupBytes <= 0 || rehearsal.BackupBytes > backupdb.MaxRestoreBytes {
		if err == nil {
			err = errors.New("update database rollback rehearsal failed")
		}
		return "", err
	}
	return p.publishDatabaseBackup(ctx, operation, path, rehearsal)
}

type updateBackupFile interface {
	io.Writer
	Sync() error
	Close() error
	Name() string
}

type updateBackupOps struct {
	lstat         func(string) (os.FileInfo, error)
	mkdir         func(string, os.FileMode) error
	createTemp    func(string, string) (updateBackupFile, error)
	open          func(string) (io.ReadCloser, error)
	remove        func(string) error
	rename        func(string, string) error
	syncDirectory func(string) error
}

var productionUpdateBackupOps = updateBackupOps{
	lstat: os.Lstat, mkdir: os.Mkdir,
	createTemp:    func(directory, pattern string) (updateBackupFile, error) { return os.CreateTemp(directory, pattern) },
	open:          func(path string) (io.ReadCloser, error) { return os.Open(path) },
	remove:        os.Remove,
	rename:        os.Rename,
	syncDirectory: syncUpdateBackupDirectory,
}

func (p *BrokerProvider) backupFilesystem() updateBackupOps {
	if p != nil && p.backupOps.lstat != nil && p.backupOps.mkdir != nil && p.backupOps.createTemp != nil && p.backupOps.open != nil &&
		p.backupOps.remove != nil && p.backupOps.rename != nil && p.backupOps.syncDirectory != nil {
		return p.backupOps
	}
	return productionUpdateBackupOps
}

func (p *BrokerProvider) publishDatabaseBackup(ctx context.Context, operation model.UpdateOperation, source string, rehearsal backupdb.RestoreRehearsal) (string, error) {
	if p == nil || ctx == nil || filepath.Base(filepath.Clean(p.Root)) != "update-cache" || !safeID(operation.OperationID, 96) ||
		!rehearsal.Possible || !validDigest(rehearsal.BackupDigest) || rehearsal.BackupBytes <= 0 || rehearsal.BackupBytes > backupdb.MaxRestoreBytes {
		return "", ErrProviderUnavailable
	}
	root, err := filepath.Abs(p.Root)
	if err != nil {
		return "", err
	}
	ops := p.backupFilesystem()
	if err := ensureUpdateBackupDirectory(ops, root, 0o700); err != nil {
		return "", err
	}
	operationRoot := filepath.Join(root, operation.OperationID)
	if err := ensureUpdateBackupDirectory(ops, operationRoot, 0o700); err != nil {
		return "", err
	}
	destination := filepath.Join(operationRoot, "database-rollback.db")
	if digest, digestErr := updateBackupFileDigest(ops, destination, backupdb.MaxRestoreBytes); digestErr == nil {
		if digest != rehearsal.BackupDigest {
			return "", errors.New("update database rollback artifact changed")
		}
		if err := ops.syncDirectory(operationRoot); err != nil {
			return "", err
		}
		return digest, nil
	} else if !errors.Is(digestErr, os.ErrNotExist) {
		return "", digestErr
	}

	output, err := ops.createTemp(operationRoot, "database-rollback-*.partial")
	if err != nil {
		return "", err
	}
	partial := output.Name()
	published := false
	defer func() {
		if !published {
			_ = ops.remove(partial)
		}
	}()
	input, err := os.Open(source) // #nosec G304 -- generated bounded backup path.
	if err != nil {
		_ = output.Close()
		return "", err
	}
	written, copyErr := io.Copy(output, io.LimitReader(&updateContextReader{ctx: ctx, reader: input}, backupdb.MaxRestoreBytes+1))
	syncErr, outputCloseErr, inputCloseErr := output.Sync(), output.Close(), input.Close()
	if copyErr != nil || syncErr != nil || outputCloseErr != nil || inputCloseErr != nil || written != rehearsal.BackupBytes || written > backupdb.MaxRestoreBytes {
		return "", errors.Join(copyErr, syncErr, outputCloseErr, inputCloseErr, errors.New("update database rollback copy failed"))
	}
	digest, err := updateBackupFileDigest(ops, partial, backupdb.MaxRestoreBytes)
	if err != nil || digest != rehearsal.BackupDigest {
		return "", errors.Join(err, errors.New("update database rollback digest changed"))
	}
	if err := ops.rename(partial, destination); err != nil {
		return "", err
	}
	published = true
	if err := ops.syncDirectory(operationRoot); err != nil {
		return "", err
	}
	reopened, err := updateBackupFileDigest(ops, destination, backupdb.MaxRestoreBytes)
	if err != nil || reopened != rehearsal.BackupDigest {
		return "", errors.Join(err, errors.New("published update database rollback changed"))
	}
	return reopened, nil
}

func ensureUpdateBackupDirectory(ops updateBackupOps, path string, mode os.FileMode) error {
	info, err := ops.lstat(path)
	if err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("update backup directory is unsafe")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := ops.mkdir(path, mode); err != nil {
		return err
	}
	return ops.syncDirectory(filepath.Dir(path))
}

func updateBackupFileDigest(ops updateBackupOps, path string, limit int64) (string, error) {
	reader, err := ops.open(path)
	if err != nil {
		return "", err
	}
	digest, digestErr := boundedReaderDigest(reader, limit)
	closeErr := reader.Close()
	return digest, errors.Join(digestErr, closeErr)
}

func boundedReaderDigest(reader io.Reader, limit int64) (string, error) {
	if reader == nil || limit <= 0 {
		return "", errors.New("bounded file digest rejected input")
	}
	hash := sha256.New()
	written, err := io.Copy(hash, io.LimitReader(reader, limit+1))
	if err != nil || written <= 0 || written > limit {
		return "", errors.Join(err, errors.New("bounded file digest rejected input"))
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

type updateContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (reader *updateContextReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.reader.Read(buffer)
}

func (p *BrokerProvider) openDatabaseRollback(operation model.UpdateOperation) (*os.File, error) {
	if p == nil || filepath.Base(filepath.Clean(p.Root)) != "update-cache" || !safeID(operation.OperationID, 96) || !validDigest(operation.BackupRef) {
		return nil, ErrRecoveryRequired
	}
	root, err := filepath.Abs(p.Root)
	if err != nil {
		return nil, ErrRecoveryRequired
	}
	path := filepath.Join(root, operation.OperationID, "database-rollback.db")
	relative, err := filepath.Rel(root, path)
	if err != nil || relative != filepath.Join(operation.OperationID, "database-rollback.db") {
		return nil, ErrRecoveryRequired
	}
	file, err := os.Open(path) // #nosec G304 -- exact operation-owned rollback path.
	if err != nil {
		return nil, ErrRecoveryRequired
	}
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > backupdb.MaxRestoreBytes {
		_ = file.Close()
		return nil, ErrRecoveryRequired
	}
	return file, nil
}

func (p *BrokerProvider) Activate(ctx context.Context, operation model.UpdateOperation) error {
	if p.configuration != nil || p.providerMaintenanceFor(operation) {
		if proof, err := p.providerProof(ctx, operation); err != nil {
			return err
		} else if proof != nil {
			return p.activateProvider(ctx, operation, *proof)
		}
		if p.providerMaintenanceFor(operation) {
			return ErrRecoveryRequired
		}
	}
	identity := releaseIdentityFromOperation(operation)
	ref := updateRef(operation, "prepared")
	rollback := updateRef(operation, "rollback")
	var result contract.ActivateResultV1
	if err := p.mutate(ctx, broker.VerbUpdateActivate, operation, 800_002, contract.ActivateRequestV1{Release: identity,
		PreparedRef: ref, RollbackRef: rollback, ExpectedMode: "native"}, &result); err != nil {
		return err
	}
	if result.ProviderRevision != contract.ProviderRevision || result.ActiveSequence != operation.Sequence || result.ActiveDigest != operation.ManifestDigest {
		return errors.Join(ErrRevisionMismatch, errActivationOutcomePending)
	}
	if result.RestartRequired {
		// The broker has rotated its client manifest to the new generation.
		return ErrRestartPending
	}
	return nil
}

func (p *BrokerProvider) VerifyActive(ctx context.Context, operation model.UpdateOperation) (bool, error) {
	if p.configuration != nil || p.providerMaintenanceFor(operation) {
		if proof, err := p.providerProof(ctx, operation); err != nil {
			if p.providerMaintenanceFor(operation) && errors.Is(err, ErrProviderUnavailable) {
				return false, ErrRestartPending
			}
			return false, err
		} else if proof != nil {
			return p.verifyProvider(ctx, operation, *proof, false)
		}
		if p.providerMaintenanceFor(operation) {
			return false, ErrRecoveryRequired
		}
	}
	var result contract.VerifyResultV1
	err := p.mutate(ctx, broker.VerbUpdateVerify, operation, 800_003, contract.VerifyRequestV1{Release: releaseIdentityFromOperation(operation),
		PreparedRef: updateRef(operation, "prepared"), RollbackRef: updateRef(operation, "rollback")}, &result)
	if err != nil {
		if errors.Is(err, ErrProviderUnavailable) {
			return false, ErrRestartPending
		}
		return false, err
	}
	if !result.Verified && result.HealthRevision == "restart-pending" {
		return false, ErrRestartPending
	}
	return result.ProviderRevision == contract.ProviderRevision && result.Verified && result.ManagementReady &&
		result.VerifiedSequence == operation.Sequence && result.VerifiedDigest == operation.ManifestDigest, nil
}

func (p *BrokerProvider) Rollback(ctx context.Context, operation model.UpdateOperation) (bool, error) {
	if p.configuration != nil || p.providerMaintenanceFor(operation) {
		if proof, err := p.providerProof(ctx, operation); err != nil {
			return false, err
		} else if proof != nil {
			return p.rollbackProvider(ctx, operation, *proof)
		}
		if p.providerMaintenanceFor(operation) {
			return false, ErrRecoveryRequired
		}
	}
	dbPath := configstorage.GetDBPath()
	if runtime.GOOS != "linux" || dbPath != contract.NativeRollbackDatabasePath(os.Geteuid() == 0) {
		return false, ErrRecoveryRequired
	}
	backup, err := p.openDatabaseRollback(operation)
	if err != nil {
		return false, err
	}
	defer backup.Close()
	candidate, err := backupdb.StageSignedRollback(ctx, dbPath, backup, operation.BackupRef, func(db *gorm.DB) error {
		repository := Repository{DB: func() *gorm.DB { return db }}
		_, err := repository.rebindRestoredRollback(ctx, operation, operation.ReasonCode)
		return err
	})
	if err != nil {
		return false, errors.Join(ErrRecoveryRequired, err)
	}
	defer candidate.Close()
	binding := contract.RollbackDatabaseV1{BackupDigest: operation.BackupRef, DatabaseDigest: candidate.DatabaseDigest}
	var result contract.RollbackResultV1
	err = p.mutate(ctx, broker.VerbUpdateRollback, operation, 800_004, contract.RollbackRequestV1{Release: releaseIdentityFromOperation(operation),
		RollbackRef: updateRef(operation, "rollback"), ReasonCode: operation.ReasonCode, Database: &binding}, &result)
	if errors.Is(err, ErrProviderUnavailable) {
		// A lost reply never grants commit authority. The existing startup
		// reconciliation retries this bound operation with a fresh fence.
		return false, errRollbackBrokerReplyPending
	}
	if err != nil {
		return false, err
	}
	if result.ProviderRevision != contract.ProviderRevision || !result.ManagementReady {
		return false, ErrRevisionMismatch
	}
	if result.RolledBack && result.Database == nil {
		return true, nil // The prepared executable never became active.
	}
	if result.Database == nil || result.RolledBack || result.Database.Validate() != nil || result.Database.Database != binding ||
		result.Database.OperationID != operation.OperationID || result.Database.ManifestDigest != operation.ManifestDigest ||
		result.Database.ArtifactDigest != operation.ArtifactSetDigest {
		return false, ErrRevisionMismatch
	}
	if err := candidate.Commit(ctx, *result.Database); !errors.Is(err, backupdb.ErrSignedRollbackRestart) {
		return false, errors.Join(ErrRecoveryRequired, err)
	}
	return false, ErrRestartPending
}

func (p *BrokerProvider) Reconcile(ctx context.Context, operation model.UpdateOperation) (State, error) {
	if p == nil || p.Client == nil {
		return StateRecoveryRequired, ErrProviderUnavailable
	}
	var result contract.ObservationV1
	_, err := p.Client.Invoke(ctx, broker.Call{Verb: broker.VerbUpdateObserve, OperationID: operation.OperationID + "-reconcile",
		Timeout: 15 * time.Second, Payload: contract.EmptyV1{}}, &result)
	if err != nil {
		if !p.providerMaintenanceFor(operation) && State(operation.State) == StateRollingBack {
			return StateRollingBack, nil
		}
		if activationInProgress(operation) {
			return State(operation.State), errActivationOutcomePending
		}
		return StateRecoveryRequired, ErrProviderUnavailable
	}
	if result.ProviderRevision != contract.ProviderRevision {
		return StateRecoveryRequired, ErrRevisionMismatch
	}
	if p.providerMaintenanceFor(operation) && !providerProofMatchesOperation(operation, result) {
		return StateRecoveryRequired, ErrRecoveryRequired
	}
	return reconcileBrokerObservation(operation, result)
}

func reconcileBrokerObservation(operation model.UpdateOperation, result contract.ObservationV1) (State, error) {
	if proof := result.ProviderMaintenance; proof != nil && proof.OperationID == operation.OperationID {
		if !providerProofMatchesOperation(operation, result) {
			return StateRecoveryRequired, ErrRecoveryRequired
		}
		switch proof.Phase {
		case "CHECKPOINTED", "VALIDATED":
			return StateRollbackPending, nil
		case "ACTIVATED", "COMMITTED":
			return StateVerifyingActive, nil
		case "ROLLED_BACK", "ROLLBACK_VERIFIED":
			return StateRollingBack, nil
		default:
			return StateRecoveryRequired, ErrRecoveryRequired
		}
	}
	ref := updateRef(operation, "rollback")
	live := result.RollbackAvailable && result.RollbackOperationID == operation.OperationID &&
		result.RollbackManifestDigest == operation.ManifestDigest && result.RollbackRef == ref
	prepared := result.PreparedRollbackAvailable && result.PreparedRollbackOperationID == operation.OperationID &&
		result.PreparedRollbackManifestDigest == operation.ManifestDigest && result.PreparedRollbackRef == ref
	if State(operation.State) == StateRollingBack && (live || prepared) {
		return StateRollingBack, nil
	}
	if result.OrdinaryUpdate != nil {
		identity := releaseIdentityFromOperation(operation)
		identity.CoreProvider = result.OrdinaryUpdate.CoreProvider
		if !result.OrdinaryUpdate.Matches(operation.OperationID, identity) {
			return StateRecoveryRequired, ErrRecoveryRequired
		}
	}
	active := operation.Sequence != 0 && result.ActiveSequence == operation.Sequence && result.ActiveDigest == operation.ManifestDigest
	switch {
	case active && live && result.VerifiedSequence == operation.Sequence && result.VerifiedDigest == operation.ManifestDigest && result.ManagementReady:
		return StateApplied, nil
	case active && (live || prepared):
		return StateVerifyingActive, nil
	case prepared && result.ActiveSequence == result.PreparedRollbackTargetSequence &&
		result.ActiveDigest == result.PreparedRollbackTargetDigest && result.MaxActivatedSequence < operation.Sequence:
		return StateRollbackPending, nil
	default:
		return StateRecoveryRequired, ErrRecoveryRequired
	}
}

func (p *BrokerProvider) mutate(ctx context.Context, verb broker.Verb, operation model.UpdateOperation, ordinal uint64, payload, target any) error {
	if p == nil || p.Client == nil || !safeID(operation.OperationID, 96) || operation.Revision == 0 || !validDigest(operation.ManifestDigest) {
		return ErrProviderUnavailable
	}
	// Revisions are local to a durable Update operation. A journal-wide fence
	// would make the next operation inherit the preceding operation's revision.
	resource := "release-activation:" + broker.Digest([]byte(operation.OperationID))
	data, _ := json.Marshal(struct {
		Verb     broker.Verb
		ID       string
		Rev      uint64
		Resource string
		Body     any
	}{verb, operation.OperationID, operation.Revision, resource, payload})
	digest := broker.Digest(data)
	_, err := p.Client.Invoke(ctx, broker.Call{Verb: verb, OperationID: operation.OperationID,
		IdempotencyKey: "update-" + digest[:48], Fence: broker.Fence{Resource: resource, Sequence: operation.Revision*1_000_000 + ordinal,
			Token: broker.Digest([]byte(operation.OperationID + ":" + operation.ManifestDigest))},
		Expected: broker.Revisions{Provider: contract.ProviderRevision, Configuration: operation.DeploymentRevision},
		Timeout:  2 * time.Minute, Payload: payload}, target)
	if err != nil {
		var public *broker.PublicError
		if errors.As(err, &public) {
			switch public.Code {
			case broker.CodeFence, broker.CodeRevision, broker.CodeIdempotency:
				return ErrRevisionMismatch
			case broker.CodeInvalidRequest, broker.CodeUnauthorized, broker.CodeUnsupported,
				broker.CodeCapability, broker.CodeDeadline, broker.CodeValidation:
				return ErrProviderUnavailable
			default:
				// A handler or receipt failure can be reported after activation's
				// durable state was already published.
				if verb == broker.VerbUpdateActivate {
					return errActivationOutcomePending
				}
			}
		} else if verb == broker.VerbUpdateActivate && errors.Is(err, broker.ErrOutcomeUnconfirmed) {
			return errActivationOutcomePending
		}
		return ErrProviderUnavailable
	}
	return nil
}

func releaseIdentity(operation model.UpdateOperation, verified release.Verified, artifacts []release.Artifact) (contract.ReleaseIdentityV1, error) {
	if len(artifacts) != 1 || verified.Digest != operation.ManifestDigest ||
		release.ArtifactSetDigest(artifacts) != operation.ArtifactSetDigest {
		return contract.ReleaseIdentityV1{}, errors.New("update release trust binding rejected")
	}
	identity := releaseIdentityFromOperation(operation)
	identity.Artifacts = make([]contract.ArtifactIdentityV1, 0, len(artifacts))
	for _, artifact := range artifacts {
		trusted, err := verified.ArtifactIdentity(artifact)
		if err != nil || trusted.Owner != "panel" || trusted.Version != operation.Version || trusted.Platform != operation.Platform ||
			trusted.Arch != operation.Arch || trusted.Kind != "panel-"+operation.BinaryProfile {
			return contract.ReleaseIdentityV1{}, errors.New("update artifact trust binding rejected")
		}
		identity.Artifacts = append(identity.Artifacts, artifactIdentity(artifact))
		identity.CoreProvider = trusted.CoreProvider
	}
	if contract.ValidateRelease(identity) != nil {
		return contract.ReleaseIdentityV1{}, errors.New("update release projection is invalid")
	}
	return identity, nil
}

func artifactIdentity(artifact release.Artifact) contract.ArtifactIdentityV1 {
	return contract.ArtifactIdentityV1{Name: artifact.Name, Role: artifact.Role, Platform: artifact.Platform, Arch: artifact.Arch,
		MediaType: artifact.MediaType, Size: artifact.Size, SHA256: artifact.SHA256, Provenance: artifact.Provenance, CoreProvider: artifact.CoreProvider}
}

func releaseIdentityFromOperation(operation model.UpdateOperation) contract.ReleaseIdentityV1 {
	return contract.ReleaseIdentityV1{ReleaseID: operation.ReleaseID, Sequence: operation.Sequence, Version: operation.Version, ManifestDigest: operation.ManifestDigest,
		ArtifactSetDigest: operation.ArtifactSetDigest, BinaryProfile: operation.BinaryProfile, DeploymentRevision: operation.DeploymentRevision,
		MigrationSetDigest: operation.MigrationSetDigest, RestartClass: operation.RestartClass, RollbackClass: operation.RollbackClass}
}

func updateRef(operation model.UpdateOperation, kind string) string {
	return contract.SemanticReference(kind, operation.OperationID, operation.ManifestDigest)
}

func containsUpdateVerbs(verbs []broker.Verb) bool {
	set := map[broker.Verb]bool{}
	for _, verb := range verbs {
		set[verb] = true
	}
	for _, verb := range []broker.Verb{broker.VerbUpdateObserve, broker.VerbUpdateStage, broker.VerbUpdatePrepare,
		broker.VerbUpdateActivate, broker.VerbUpdateVerify, broker.VerbUpdateRollback} {
		if !set[verb] {
			return false
		}
	}
	return true
}

func (p *BrokerProvider) String() string { return fmt.Sprintf("update-broker(%s)", p.Source.ID) }
