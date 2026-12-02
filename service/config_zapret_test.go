package service

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-ui/internal/entities/outbounds"
	broker "github.com/MalenkiySolovey/solovey-ui/internal/ops/privilegedbroker"
)

func TestZapretAcquireFailureRetiresOnlyPossiblyDispatchedAttempts(t *testing.T) {
	const attempt = "pending-generation"
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"unregistered", broker.Failure(broker.CodeUnsupported, "broker verb is not registered"), ""},
		{"missing reply", io.ErrUnexpectedEOF, attempt},
		{"deadline", context.DeadlineExceeded, attempt},
		{"execution", broker.Failure(broker.CodeExecution, "failed to start the engine"), attempt},
		{"validation", broker.Failure(broker.CodeValidation, "invalid policy"), attempt},
		{"recovery required", broker.Failure(broker.CodeRecoveryRequired, "previous generation must be retired"), attempt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pending := attempt
			failure := handleZapretBrokerFailure(tc.err, &pending)
			if pending != tc.want || !errors.Is(failure, outbounds.ErrZapretPacketPathUnqualified) {
				t.Fatalf("pending acquire = %q, error = %v", pending, failure)
			}
			if tc.want != "" && !errors.Is(failure, tc.err) {
				t.Fatalf("broker cause lost: %v", failure)
			}
		})
	}
}

func TestZapretPreflightExplainsMissingPacketAdapter(t *testing.T) {
	errorResponse := broker.Failure(broker.CodeUnsupported, "broker verb is not registered")
	result := handleZapretBrokerFailure(errorResponse, nil)
	var rejection *broker.PublicError
	if !errors.Is(result, outbounds.ErrZapretPacketPathUnqualified) || !errors.As(result, &rejection) ||
		rejection.Code != broker.CodeUnsupported || !strings.Contains(rejection.Safe, "retain denial") {
		t.Fatalf("missing adapter must be explained without claiming admission: %v", result)
	}
}
