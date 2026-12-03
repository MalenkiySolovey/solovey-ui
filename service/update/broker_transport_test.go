package update

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/MalenkiySolovey/solovey-ui/database/model"
	broker "github.com/MalenkiySolovey/solovey-ui/internal/ops/privilegedbroker"
	contract "github.com/MalenkiySolovey/solovey-ui/internal/ops/updatebroker"
)

func TestBrokerActivationRequiresMatchingRestartConfirmation(t *testing.T) {
	operation := model.UpdateOperation{OperationID: "update-operation:wire-activation", Revision: 7, Sequence: 12,
		ManifestDigest: lifecycleDigest("wire-manifest"), DeploymentRevision: lifecycleDigest("wire-deployment")}
	reply := contract.ActivateResultV1{ProviderRevision: contract.ProviderRevision, ActiveSequence: operation.Sequence,
		ActiveDigest: operation.ManifestDigest, RestartRequired: true}
	for _, tc := range []struct {
		name      string
		mutate    func(*contract.ActivateResultV1)
		refused   broker.ErrorCode
		closeWire bool
		wrongWire bool
		uncertain bool
		want      error
	}{
		{name: "restart", want: ErrRestartPending},
		{name: "no restart", mutate: func(r *contract.ActivateResultV1) { r.RestartRequired = false }},
		{name: "wrong revision", mutate: func(r *contract.ActivateResultV1) { r.ProviderRevision = "changed" }, uncertain: true, want: ErrRevisionMismatch},
		{name: "wrong sequence", mutate: func(r *contract.ActivateResultV1) { r.ActiveSequence++ }, uncertain: true, want: ErrRevisionMismatch},
		{name: "wrong digest", mutate: func(r *contract.ActivateResultV1) { r.ActiveDigest = lifecycleDigest("other") }, uncertain: true, want: ErrRevisionMismatch},
		{name: "definite refusal", refused: broker.CodeUnauthorized, want: ErrProviderUnavailable},
		{name: "in-flight execution failure", refused: broker.CodeExecution, uncertain: true, want: errActivationOutcomePending},
		{name: "receipt failure", refused: broker.CodeRecoveryRequired, uncertain: true, want: errActivationOutcomePending},
		{name: "reply lost after request", closeWire: true, uncertain: true, want: errActivationOutcomePending},
		{name: "reply for another request", wrongWire: true, uncertain: true, want: errActivationOutcomePending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := reply
			if tc.mutate != nil {
				tc.mutate(&result)
			}
			payload, digest, err := broker.MarshalPayload(result)
			if err != nil {
				t.Fatal(err)
			}
			clientSide, serverSide := net.Pipe()
			t.Cleanup(func() { _ = clientSide.Close(); _ = serverSide.Close() })
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				var request broker.Request
				if err := broker.ReadFrame(serverSide, &request, broker.MaxRequestBytes); err != nil {
					done <- err
					return
				}
				if tc.closeWire {
					done <- serverSide.Close()
					return
				}
				response := broker.Response{ProtocolVersion: broker.ProtocolVersion, CapabilityRevision: broker.CapabilityRevision,
					RequestID: request.RequestID, OperationID: request.OperationID, Verb: broker.VerbUpdateActivate, OK: tc.refused == "",
					Payload: payload, PayloadDigest: digest}
				response.Code = tc.refused
				if tc.wrongWire {
					response.RequestID += "-old"
				}
				done <- broker.WriteFrame(serverSide, response, broker.MaxResponseBytes)
			}()
			provider := &BrokerProvider{Client: &broker.Client{Role: broker.RolePanel, BootID: "update-wire-fixture",
				Dial: func(context.Context, string) (net.Conn, error) { return clientSide, nil }}}
			actual := provider.Activate(ctx, operation)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if !errors.Is(actual, tc.want) || errors.Is(actual, errActivationOutcomePending) != tc.uncertain {
				t.Fatalf("activate error = %v, want %v", actual, tc.want)
			}
		})
	}
	t.Run("unavailable before dispatch", func(t *testing.T) {
		provider := &BrokerProvider{Client: &broker.Client{Role: broker.RolePanel, BootID: "update-wire-fixture",
			Dial: func(context.Context, string) (net.Conn, error) { return nil, net.ErrClosed }}}
		if err := provider.Activate(t.Context(), operation); !errors.Is(err, ErrProviderUnavailable) || errors.Is(err, errActivationOutcomePending) {
			t.Fatalf("pre-dispatch failure = %v", err)
		}
	})
}

func TestUpdateMutationWireEnvelopePassesBrokerAuthorityValidation(t *testing.T) {
	for _, verb := range []broker.Verb{broker.VerbUpdateStage, broker.VerbUpdateRelease,
		broker.VerbUpdatePrepare, broker.VerbUpdateActivate, broker.VerbUpdateVerify, broker.VerbUpdateRollback} {
		t.Run(string(verb), func(t *testing.T) {
			clientSide, serverSide := net.Pipe()
			t.Cleanup(func() { _ = clientSide.Close(); _ = serverSide.Close() })
			now := time.Now().UTC()
			done := make(chan error, 1)
			go func() {
				var request broker.Request
				if err := broker.ReadFrame(serverSide, &request, broker.MaxRequestBytes); err != nil {
					done <- err
					return
				}
				err := request.Validate(now, broker.Definition{Role: broker.RolePanel, Mutation: true})
				response := broker.Response{ProtocolVersion: broker.ProtocolVersion, CapabilityRevision: broker.CapabilityRevision,
					RequestID: request.RequestID, OperationID: request.OperationID, Verb: request.Verb, OK: err == nil}
				if err != nil {
					response.Code, response.Message = broker.CodeInvalidRequest, "mutation envelope rejected"
				}
				if writeErr := broker.WriteFrame(serverSide, response, broker.MaxResponseBytes); err == nil {
					err = writeErr
				}
				done <- err
			}()
			provider := &BrokerProvider{Client: &broker.Client{Role: broker.RolePanel, BootID: "update-wire-fixture",
				Now:  func() time.Time { return now },
				Dial: func(context.Context, string) (net.Conn, error) { return clientSide, nil }}}
			operation := model.UpdateOperation{OperationID: "update-operation:wire-authority", Revision: 1,
				ManifestDigest: lifecycleDigest("wire-manifest"), DeploymentRevision: lifecycleDigest("wire-deployment")}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			err := provider.mutate(ctx, verb, operation, 1, struct{}{}, nil)
			if validationErr := <-done; validationErr != nil {
				t.Fatalf("real Update mutation envelope cannot pass the broker gate: %v", validationErr)
			}
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
