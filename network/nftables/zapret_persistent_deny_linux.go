//go:build linux && !minimal

package nftables

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/MalenkiySolovey/solovey-ui/network/planner"
	"github.com/mdlayher/netlink"
	"golang.org/x/sys/unix"
)

const (
	nftTableFlagPersist = 4
	nftBatchGeneration  = 1 // NFNL_BATCH_GENID
	nftPersistentOwner  = nftTableFlagOwner | nftTableFlagPersist
)

// ZapretDenyCheckpoint is retained by the broker's journal before any new
// generation can issue marked sockets. It is not an admission grant.
type ZapretDenyCheckpoint struct {
	BootID     string `json:"bootId"`
	Namespace  uint64 `json:"namespace"`
	Generation string `json:"generation"`
	Handle     uint64 `json:"handle"`
	RulesSHA   string `json:"rulesSHA256"`
}

// PersistentZapretDeny is the standalone broker's retained deny, not its
// live admission table. Close releases only the socket; the kernel keeps
// the deny until the verified owner explicitly retires it.
type PersistentZapretDeny struct {
	table      *ZapretOwnedTable
	checkpoint ZapretDenyCheckpoint
}

func persistentZapretDenyDraft(bootID, generation string, tun *planner.ZapretTUNScope, replies bool) ([]byte, uint32, *zapretBatch, error) {
	if bootID == "" || !validSHA256(generation) {
		return nil, 0, nil, errors.New("invalid persistent Zapret deny generation")
	}
	shape, chains := zapretDenyShape(bootID, tun, replies)
	marker := sha256.Sum256(append(append([]byte(generation), 0), shape...))
	comment := zapretTableComment("retained:" + hex.EncodeToString(marker[:]))
	batch, err := buildZapretDeny(comment, nftPersistentOwner, tun, replies)
	return comment, chains, batch, err
}

// CreatePersistentZapretDeny only creates a new table; it never changes an
// existing one. A caller must persist the checkpoint before exposing grants.
func CreatePersistentZapretDeny(ctx context.Context, namespace uint64, bootID, generation string, tun *planner.ZapretTUNScope, replies bool) (*PersistentZapretDeny, error) {
	comment, chains, batch, err := persistentZapretDenyDraft(bootID, generation, tun, replies)
	if err != nil {
		return nil, err
	}
	table, err := createZapretTable(ctx, namespace, planner.ZapretDenyTable, chains, comment, nftPersistentOwner, batch.finish())
	if err != nil {
		return nil, err
	}
	_, digest, err := observePersistentZapretDeny(ctx, table, batch, table.handle, nftPersistentOwner, table.port)
	if err != nil {
		// A grant cannot have been issued. Without a confirmed observation,
		// leave the deny closed rather than guessing which resources to remove.
		return nil, errors.Join(err, table.Close())
	}
	return &PersistentZapretDeny{table, ZapretDenyCheckpoint{BootID: bootID, Namespace: namespace, Generation: generation, Handle: table.handle, RulesSHA: digest}}, nil
}

// ReclaimPersistentZapretDeny claims the exact orphaned table recorded by the
// broker. The current boot and namespace are observed by the broker, not Panel.
func ReclaimPersistentZapretDeny(ctx context.Context, namespace uint64, bootID string, prior ZapretDenyCheckpoint, tun *planner.ZapretTUNScope, replies bool) (_ *PersistentZapretDeny, failure error) {
	if prior.BootID != bootID || prior.Namespace != namespace || prior.Handle == 0 || !validSHA256(prior.RulesSHA) {
		return nil, errors.New("retained Zapret deny checkpoint does not match this boot or namespace")
	}
	comment, chains, batch, err := persistentZapretDenyDraft(bootID, prior.Generation, tun, replies)
	if err != nil {
		return nil, err
	}
	conn, err := netlink.Dial(unix.NETLINK_NETFILTER, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if failure != nil {
			failure = errors.Join(failure, conn.Close())
		}
	}()
	if err := checkZapretTableNamespace(conn, namespace); err != nil {
		return nil, err
	}
	table := &ZapretOwnedTable{conn: conn, name: planner.ZapretDenyTable, chains: chains, comment: comment, handle: prior.Handle}
	generation, digest, err := observePersistentZapretDeny(ctx, table, batch, prior.Handle, nftTableFlagPersist, 0)
	if err != nil || digest != prior.RulesSHA {
		return nil, errors.Join(errors.New("retained Zapret deny differs from its checkpoint"), err)
	}
	// NEWTABLE may create an absent table even without CREATE. Require the
	// observed nonzero generation in the kernel batch and the same handle
	// after it; never retry a failed mutation with a fresh generation.
	claim, err := zapretNFTMessage(unix.NFT_MSG_NEWTABLE, netlink.Acknowledge,
		zapretNftString(unix.NFTA_TABLE_NAME, table.name), zapretNftUint32(unix.NFTA_TABLE_FLAGS, nftPersistentOwner))
	if err != nil {
		return nil, err
	}
	if table.port, err = mutatePersistentZapretDeny(ctx, table, generation, claim); err != nil {
		return nil, fmt.Errorf("reclaim persistent Zapret deny: %w", err)
	}
	if handle, err := table.observeOwner(nftPersistentOwner, table.port); err != nil || handle != prior.Handle {
		return nil, errors.Join(errors.New("reclaimed Zapret deny did not retain its exact handle"), err)
	}
	return &PersistentZapretDeny{table, prior}, nil
}

func (d *PersistentZapretDeny) Checkpoint() ZapretDenyCheckpoint { return d.checkpoint }

func (d *PersistentZapretDeny) Close() error { return d.table.Close() }

// DiscardUncommittedZapretDeny cleans up a create whose ACK or subsequent
// checkpoint was lost. The caller must hold a durable, never-leased intent
// for this broker-generated nonce. This is not a path to reclaim an owner.
func DiscardUncommittedZapretDeny(ctx context.Context, namespace uint64, bootID, nonce string, tun *planner.ZapretTUNScope, replies bool) error {
	comment, chains, _, err := persistentZapretDenyDraft(bootID, nonce, tun, replies)
	if err != nil {
		return err
	}
	table, err := openPersistentDenyWitness(ctx, namespace)
	if err != nil {
		return err
	}
	defer table.Close()
	table.comment, table.chains = comment, chains
	generation, err := zapretNFTGeneration(table.conn)
	if err != nil {
		return err
	}
	handle, err := table.observeOwner(nftTableFlagPersist, 0)
	if errors.Is(err, unix.ENOENT) {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("uncommitted Zapret deny does not match the create intent: %w", err)
	}
	// The exact stamped orphan was observed with no live owner. Delete that
	// handle only, fenced by the generation observed before reading the stamp.
	return removePersistentDenyHandle(ctx, table, generation, handle)
}

// PersistentZapretDenyAbsent distinguishes a confirmed absent table from a
// failed inventory query. It does not authorize any existing table by name.
func PersistentZapretDenyAbsent(ctx context.Context, namespace uint64) (bool, error) {
	table, err := openPersistentDenyWitness(ctx, namespace)
	if err != nil {
		return false, err
	}
	defer table.Close()
	if _, err = table.readTable(); errors.Is(err, unix.ENOENT) {
		return true, ctx.Err()
	}
	return false, err
}

func openPersistentDenyWitness(ctx context.Context, namespace uint64) (*ZapretOwnedTable, error) {
	conn, err := netlink.Dial(unix.NETLINK_NETFILTER, nil)
	if err != nil {
		return nil, err
	}
	table := &ZapretOwnedTable{conn: conn, name: planner.ZapretDenyTable}
	if err := errors.Join(checkZapretTableNamespace(conn, namespace), table.setDeadline(ctx)); err != nil {
		return nil, errors.Join(err, table.Close())
	}
	return table, nil
}

func (d *PersistentZapretDeny) Verify(ctx context.Context) error {
	t := d.table
	t.mu.Lock()
	defer t.mu.Unlock()
	return d.verifyLocked(ctx)
}

func (d *PersistentZapretDeny) verifyLocked(ctx context.Context) error {
	t := d.table
	if t.conn == nil || t.handle == 0 || t.port == 0 {
		return errors.New("persistent Zapret deny owner is no longer live")
	}
	if err := t.setDeadline(ctx); err != nil {
		return err
	}
	handle, err := t.observeOwner(nftPersistentOwner, t.port)
	if err != nil || handle != d.checkpoint.Handle {
		return errors.Join(errors.New("persistent Zapret deny ownership changed"), err)
	}
	return ctx.Err()
}

// Retire only deletes the live owner's exact handle. It must run after the
// broker has stopped admission and proven that marked sockets have drained.
func (d *PersistentZapretDeny) Retire(ctx context.Context) error {
	t := d.table
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.conn == nil || t.port == 0 || t.handle == 0 {
		return errors.New("persistent Zapret deny owner is no longer live")
	}
	if err := t.setDeadline(ctx); err != nil {
		return err
	}
	generation, err := zapretNFTGeneration(t.conn)
	if err != nil {
		return err
	}
	if err := d.verifyLocked(ctx); err != nil {
		return err
	}
	if err := removePersistentDenyHandle(ctx, t, generation, d.checkpoint.Handle); err != nil {
		return fmt.Errorf("retire persistent Zapret deny: %w", err)
	}
	t.handle = 0
	return nil
}

func removePersistentDenyHandle(ctx context.Context, table *ZapretOwnedTable, generation uint32, handle uint64) error {
	if handle == 0 {
		return errors.New("persistent Zapret deny retirement requires an observed table handle")
	}
	remove, err := zapretNFTMessage(unix.NFT_MSG_DELTABLE, netlink.Acknowledge,
		netlink.Attribute{Type: nftTableHandle, Data: binary.BigEndian.AppendUint64(nil, handle)})
	if err != nil {
		return err
	}
	_, err = mutatePersistentZapretDeny(ctx, table, generation, remove)
	return err
}

func mutatePersistentZapretDeny(ctx context.Context, t *ZapretOwnedTable, generation uint32, op netlink.Message) (uint32, error) {
	if generation == 0 {
		return 0, errors.New("persistent Zapret deny mutation requires a nonzero nftables generation")
	}
	if err := t.setDeadline(ctx); err != nil {
		return 0, err
	}
	attrs, err := netlink.MarshalAttributes([]netlink.Attribute{zapretNftUint32(nftBatchGeneration, generation)})
	if err != nil {
		return 0, err
	}
	begin := zapretBatchBoundary(unix.NFNL_MSG_BATCH_BEGIN)
	begin.Data = append(begin.Data, attrs...)
	messages, err := t.conn.SendMessages([]netlink.Message{begin, op, zapretBatchBoundary(unix.NFNL_MSG_BATCH_END)})
	if err != nil {
		return 0, err
	}
	return messages[0].Header.PID, expectZapretBatchACKs(t.conn, messages[1:2])
}

func zapretNFTGeneration(conn *netlink.Conn) (uint32, error) {
	request, err := zapretNFTMessage(unix.NFT_MSG_GETGEN, 0)
	if err != nil {
		return 0, err
	}
	request.Data[0] = unix.AF_UNSPEC
	replies, err := conn.Execute(request)
	if err != nil {
		return 0, err
	}
	if len(replies) != 1 {
		return 0, errors.New("unexpected nftables generation response")
	}
	a, err := zapretNFTAttributes(replies[0], unix.NFT_MSG_NEWGEN, unix.AF_UNSPEC)
	if err != nil {
		return 0, err
	}
	var generation uint32
	for a.Next() {
		if a.Type() == unix.NFTA_GEN_ID {
			generation = a.Uint32()
		}
	}
	if a.Err() != nil || generation == 0 {
		return 0, errors.New("kernel did not provide a nonzero nftables generation")
	}
	return generation, nil
}

func zapretNFTAttributes(msg netlink.Message, op, family uint8) (*netlink.AttributeDecoder, error) {
	if msg.Header.Type != zapretNFTType(op) || msg.Header.Flags&netlink.DumpInterrupted != 0 || len(msg.Data) < 4 || msg.Data[0] != family || msg.Data[1] != unix.NFNETLINK_V0 {
		return nil, errors.New("unexpected nftables observation response")
	}
	a, err := netlink.NewAttributeDecoder(msg.Data[4:])
	if err == nil {
		a.ByteOrder = binary.BigEndian
	}
	return a, err
}

func observePersistentZapretDeny(ctx context.Context, table *ZapretOwnedTable, draft *zapretBatch, handle uint64, flags, port uint32) (uint32, string, error) {
	if err := table.setDeadline(ctx); err != nil {
		return 0, "", err
	}
	generation, err := zapretNFTGeneration(table.conn)
	if err != nil {
		return 0, "", err
	}
	if actual, err := table.observeOwner(flags, port); err != nil || handle != actual {
		return 0, "", errors.Join(errors.New("persistent Zapret deny handle changed"), err)
	}
	digest, err := zapretDenyRulesDigest(table.conn, draft)
	if err != nil {
		return 0, "", err
	}
	if after, err := zapretNFTGeneration(table.conn); err != nil || after != generation {
		return 0, "", errors.Join(errors.New("nftables changed during retained deny observation"), err)
	}
	return generation, digest, ctx.Err()
}

func zapretDenyRulesDigest(conn *netlink.Conn, draft *zapretBatch) (string, error) {
	hash := sha256.New()
	write := func(msg netlink.Message) {
		// Exclude the rotating nfgenmsg res_id and all netlink headers.
		_, _ = hash.Write(binary.BigEndian.AppendUint32(nil, uint32(len(msg.Data)-4)))
		_, _ = hash.Write(msg.Data[4:])
	}
	var rules int
	for _, op := range draft.messages {
		switch op.Header.Type {
		case zapretNFTType(unix.NFT_MSG_NEWRULE):
			rules++
		case zapretNFTType(unix.NFT_MSG_NEWCHAIN):
			a, err := zapretNFTAttributes(op, unix.NFT_MSG_NEWCHAIN, unix.NFPROTO_INET)
			if err != nil {
				return "", err
			}
			var name string
			for a.Next() {
				if a.Type() == unix.NFTA_CHAIN_NAME {
					name = a.String()
				}
			}
			if a.Err() != nil || name == "" {
				return "", errors.New("invalid retained Zapret deny chain draft")
			}
			request, err := zapretNFTMessage(unix.NFT_MSG_GETCHAIN, 0,
				zapretNftString(unix.NFTA_CHAIN_TABLE, draft.name), zapretNftString(unix.NFTA_CHAIN_NAME, name))
			if err != nil {
				return "", err
			}
			replies, err := conn.Execute(request)
			if err != nil || len(replies) != 1 {
				return "", errors.Join(errors.New("could not inspect retained Zapret deny chain"), err)
			}
			if _, err := zapretNFTAttributes(replies[0], unix.NFT_MSG_NEWCHAIN, unix.NFPROTO_INET); err != nil {
				return "", err
			}
			write(replies[0])
		}
	}
	query, err := zapretNFTMessage(unix.NFT_MSG_GETRULE, netlink.Dump, zapretNftString(unix.NFTA_RULE_TABLE, draft.name))
	if err != nil {
		return "", err
	}
	request, err := conn.Send(query)
	if err != nil {
		return "", err
	}
	for reply, err := range conn.ReceiveIter() {
		if err != nil || netlink.Validate(request, []netlink.Message{reply}) != nil || rules == 0 {
			return "", errors.Join(errors.New("invalid retained Zapret deny rule inventory"), err)
		}
		if _, err := zapretNFTAttributes(reply, unix.NFT_MSG_NEWRULE, unix.NFPROTO_INET); err != nil {
			return "", err
		}
		write(reply)
		rules--
	}
	if rules != 0 {
		return "", errors.New("retained Zapret deny rule count changed")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
