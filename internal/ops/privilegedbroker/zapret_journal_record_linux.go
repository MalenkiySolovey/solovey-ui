//go:build linux && !minimal

package privilegedbroker

import (
	"context"
	"regexp"
	"time"
)

var zapretKernelBootID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// Use one complete row per transition so an interrupted write does not
// leave an active mutation that blocks unrelated broker operations.
func (j *FileJournal) writeLocalZapretRecordLocked(ctx context.Context, resource string, value any, verb Verb, prefix, generation, peerRevision string, policy CompletionPolicy) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	sequence := j.fences[resource] + 1
	if sequence == 0 || j.sequence+1 == 0 || len(j.unresolved) != 0 {
		return Failure(CodeRecoveryRequired, "broker journal has unresolved or exhausted mutation authority")
	}
	idempotency := prefix + generation
	if _, exists := j.replays[idempotency]; exists {
		return Failure(CodeRecoveryRequired, "cannot reuse a Zapret lifecycle receipt")
	}
	payload, digest, err := MarshalPayload(value)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	request := Request{ProtocolVersion: ProtocolVersion, CapabilityRevision: CapabilityRevision, BootID: j.bootID,
		Role: RolePanel, Verb: verb, RequestID: generation, OperationID: resource,
		IdempotencyKey: idempotency, Fence: Fence{Resource: resource, Sequence: sequence, Token: generation},
		DeadlineAt: now.Add(30 * time.Second).UnixMilli(), Payload: payload, PayloadDigest: digest}
	receipt := j.newMutationReceiptLocked(request, peerRevision, now)
	response := successResponse(request)
	response.Payload, response.PayloadDigest = payload, digest
	_, err = j.commitLocked(request, receipt, response, policy, now)
	return err
}
