//go:build linux && !minimal

package privilegedbroker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/netip"

	"github.com/MalenkiySolovey/solovey-ui/network/nftables"
	"github.com/MalenkiySolovey/solovey-ui/network/planner"
)

// Broker-local receipts, never registered as RPC verbs. The create intent
// cannot authorize a grant; only a confirmed kernel checkpoint can.
const (
	zapretDenyJournalResource      = "zapret-retained-deny"
	zapretDenyJournalRetain   Verb = "zapret.deny.retain"
	zapretDenyJournalRelease  Verb = "zapret.deny.release"
	zapretDenyCreating             = "creating"
	zapretDenyHeld                 = "held"
	zapretDenyRetiring             = "retiring"
)

type zapretDenyRecord struct {
	nftables.ZapretDenyCheckpoint
	State    string                  `json:"state"`
	TUN      *planner.ZapretTUNScope `json:"tun,omitempty"`
	LocalTCP netip.Addr              `json:"localTCP,omitzero"`
	Replies  bool                    `json:"replies,omitempty"`
}

func newZapretDenyRecord(bootID string, namespace uint64, tun *planner.ZapretTUNScope, replies bool) zapretDenyRecord {
	var nonce [32]byte
	_, _ = rand.Read(nonce[:]) // Read fills nonce completely or terminates the process.
	r := zapretDenyRecord{ZapretDenyCheckpoint: nftables.ZapretDenyCheckpoint{
		BootID: bootID, Namespace: namespace, Generation: hex.EncodeToString(nonce[:]),
	}, State: zapretDenyCreating, Replies: replies}
	if tun != nil {
		copy := *tun
		r.TUN, r.LocalTCP = &copy, copy.LocalTCP
		r.TUN.LocalTCP = netip.Addr{}
	}
	return r
}

func (r zapretDenyRecord) scope() *planner.ZapretTUNScope {
	if r.TUN == nil {
		return nil
	}
	scope := *r.TUN
	scope.LocalTCP = r.LocalTCP
	return &scope
}

func (r zapretDenyRecord) matchesScope(tun *planner.ZapretTUNScope, replies bool) bool {
	return r.Replies == replies && (r.TUN == nil && tun == nil || r.TUN != nil && tun != nil && *r.scope() == *tun)
}

func (r zapretDenyRecord) valid() bool {
	if !zapretKernelBootID.MatchString(r.BootID) || r.Namespace == 0 || !digestPattern.MatchString(r.Generation) || r.TUN == nil && r.LocalTCP.IsValid() {
		return false
	}
	switch r.State {
	case zapretDenyCreating:
		return r.Handle == 0 && r.RulesSHA == ""
	case zapretDenyHeld, zapretDenyRetiring:
		return r.Handle != 0 && digestPattern.MatchString(r.RulesSHA)
	default:
		return false
	}
}

func (j *FileJournal) currentZapretDenyLocked(ctx context.Context, namespace uint64, peerRevision string) (zapretDenyRecord, error) {
	var r zapretDenyRecord
	if err := ctx.Err(); err != nil {
		return r, err
	}
	bootID, err := currentBootID()
	if err != nil || bootID != j.bootID || !zapretKernelBootID.MatchString(bootID) || namespace == 0 || !digestPattern.MatchString(peerRevision) {
		return r, Failure(CodeRecoveryRequired, "retained Zapret deny requires an observed boot, namespace and peer")
	}
	key := completedMutationKey(zapretDenyJournalResource, zapretDenyJournalRetain, zapretDenyJournalResource)
	row, exists := j.liveCompleted[key]
	if !exists {
		return r, nil
	}
	if row.Receipt == nil || row.Response == nil || !row.Response.OK || validateJournalRow(row) != nil ||
		decodeStrict(row.Payload, &r) != nil || !r.valid() || r.BootID != row.Receipt.BrokerBootID || r.Generation != row.Receipt.RequestID {
		return zapretDenyRecord{}, Failure(CodeRecoveryRequired, "retained Zapret deny journal checkpoint is invalid")
	}
	if r.BootID != bootID {
		return zapretDenyRecord{}, nil // A different verified boot cannot retain a kernel table.
	}
	if r.Namespace != namespace {
		return zapretDenyRecord{}, Failure(CodeRecoveryRequired, "retained Zapret deny belongs to a different network namespace")
	}
	return r, nil
}

func (j *FileJournal) retainZapretDenyLocked(ctx context.Context, r zapretDenyRecord, peerRevision string) error {
	if !r.valid() || r.BootID != j.bootID {
		return Failure(CodeRecoveryRequired, "invalid new Zapret deny checkpoint")
	}
	return j.writeLocalZapretRecordLocked(ctx, zapretDenyJournalResource, r, zapretDenyJournalRetain, "zapret-deny-"+r.State+"-", r.Generation, peerRevision,
		CompletionPolicy{RetainUntilRelease: true})
}

func (j *FileJournal) releaseZapretDenyLocked(ctx context.Context, r zapretDenyRecord, peerRevision string) error {
	// A short tombstone releases only this owner, not other broker receipts.
	return j.writeLocalZapretRecordLocked(ctx, zapretDenyJournalResource, r.ZapretDenyCheckpoint, zapretDenyJournalRelease, "zapret-deny-release-",
		r.Generation, peerRevision, CompletionPolicy{ReleasesVerb: zapretDenyJournalRetain})
}

func (j *FileJournal) openPersistentZapretDeny(ctx context.Context, namespace uint64, peerRevision string, tun *planner.ZapretTUNScope, replies bool) (*nftables.PersistentZapretDeny, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	r, err := j.currentZapretDenyLocked(ctx, namespace, peerRevision)
	if err != nil {
		return nil, err
	}
	switch r.State {
	case zapretDenyHeld:
		if !r.matchesScope(tun, replies) {
			return nil, Failure(CodeRecoveryRequired, "the retained Zapret deny must be retired before changing its scope")
		}
		return nftables.ReclaimPersistentZapretDeny(ctx, namespace, j.bootID, r.ZapretDenyCheckpoint, r.scope(), r.Replies)
	case zapretDenyCreating:
		if err := nftables.DiscardUncommittedZapretDeny(ctx, namespace, j.bootID, r.Generation, r.scope(), r.Replies); err != nil {
			return nil, err
		}
		if err := j.releaseZapretDenyLocked(ctx, r, peerRevision); err != nil {
			return nil, err
		}
	case zapretDenyRetiring:
		return nil, Failure(CodeRecoveryRequired, "previous Zapret deny retirement must finish before admission")
	}
	r = newZapretDenyRecord(j.bootID, namespace, tun, replies)
	if err := j.retainZapretDenyLocked(ctx, r, peerRevision); err != nil {
		return nil, err
	}
	deny, err := nftables.CreatePersistentZapretDeny(ctx, namespace, j.bootID, r.Generation, r.scope(), r.Replies)
	if err != nil {
		return nil, err // The prepared receipt owns recovery after an uncertain ACK.
	}
	r.ZapretDenyCheckpoint, r.State = deny.Checkpoint(), zapretDenyHeld
	if err := j.retainZapretDenyLocked(ctx, r, peerRevision); err != nil {
		return nil, errors.Join(err, deny.Close())
	}
	return deny, nil
}

// Retire under the same mutation fence that stops granting sockets. drain
// may be called again after restart; it must verify both the Panel and the
// kernel inventory while the exact retained deny still holds.
func (j *FileJournal) retirePersistentZapretDeny(ctx context.Context, namespace uint64, peerRevision string, deny *nftables.PersistentZapretDeny, drain func(context.Context) error) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	r, err := j.currentZapretDenyLocked(ctx, namespace, peerRevision)
	if err != nil {
		return err
	}
	if deny != nil && (r.State == zapretDenyCreating || r.ZapretDenyCheckpoint != deny.Checkpoint()) {
		return Failure(CodeRecoveryRequired, "live Zapret deny is not the journaled generation")
	}
	switch r.State {
	case "":
		absent, err := nftables.PersistentZapretDenyAbsent(ctx, namespace)
		if err != nil {
			return err
		}
		if !absent {
			return Failure(CodeRecoveryRequired, "a Zapret deny table exists with no current journal authority")
		}
		return nil
	case zapretDenyCreating:
		if err := nftables.DiscardUncommittedZapretDeny(ctx, namespace, j.bootID, r.Generation, r.scope(), r.Replies); err != nil {
			return err
		}
		return j.releaseZapretDenyLocked(ctx, r, peerRevision)
	case zapretDenyRetiring:
		// Kernel removal may have succeeded before the reply or tombstone.
		// Only this pre-drained state can accept an absent table as success.
		absent, err := nftables.PersistentZapretDenyAbsent(ctx, namespace)
		if err != nil {
			return err
		}
		if absent {
			return j.releaseZapretDenyLocked(ctx, r, peerRevision)
		}
	}
	if deny == nil {
		deny, err = nftables.ReclaimPersistentZapretDeny(ctx, namespace, j.bootID, r.ZapretDenyCheckpoint, r.scope(), r.Replies)
		if err != nil {
			return err
		}
		defer deny.Close()
	}
	if drain == nil {
		return Failure(CodeRecoveryRequired, "retained Zapret deny cannot retire without a socket drain proof")
	}
	if err := deny.Verify(ctx); err != nil {
		return err
	}
	if err := drain(ctx); err != nil {
		return err
	}
	if r.State != zapretDenyRetiring {
		r.State = zapretDenyRetiring
		if err := j.retainZapretDenyLocked(ctx, r, peerRevision); err != nil {
			return err
		}
	}
	if err := deny.Retire(ctx); err != nil {
		return err
	}
	return j.releaseZapretDenyLocked(ctx, r, peerRevision)
}
