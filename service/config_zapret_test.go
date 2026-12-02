package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-backend/storage/model"
	dbsqlite "github.com/MalenkiySolovey/solovey-ui/database/sqlite"
	"github.com/MalenkiySolovey/solovey-ui/internal/entities/outbounds"
	broker "github.com/MalenkiySolovey/solovey-ui/internal/ops/privilegedbroker"
	"github.com/MalenkiySolovey/solovey-ui/internal/zapretactivation"
)

func TestZapretExplicitOffAfterAcquireFailure(t *testing.T) {
	for _, tc := range []struct {
		name      string
		acquire   error
		uncertain bool
	}{
		{"not dispatched", broker.Failure(broker.CodeUnsupported, "broker verb is not registered"), false},
		{"reply lost", io.ErrUnexpectedEOF, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, core := maintenanceFixture(t)
			const enabled = `{"zapret":{"outboundRef":"direct-a","enabled":true,"strategyRef":"fixture"}}`
			row := model.Outbound{Tag: "direct-a", Type: "direct", Options: json.RawMessage(enabled)}
			db := dbsqlite.DB()
			if err := db.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
			var batch string
			var releases int
			var confirmRetirement bool
			call := func(_ context.Context, call broker.Call, _ any) error {
				switch call.Verb {
				case broker.VerbZapretAcquire:
					if batch != "" {
						t.Fatal("unexpected second acquire")
					}
					batch = call.Payload.(zapretactivation.BatchRequest).BatchID
					return tc.acquire
				case broker.VerbZapretRelease:
					releases++
					if call.Payload.(zapretactivation.Retirement).BatchID != batch {
						t.Fatal("release did not carry the original batch identity")
					}
					if !confirmRetirement {
						return io.ErrUnexpectedEOF
					}
					return nil
				default:
					t.Fatalf("unexpected broker call: %s", call.Verb)
					return nil
				}
			}
			// Go test lacks the installed binary's complete module identity.
			// Start at the already-attested boundary; production still checks it.
			start := func() error {
				return s.startCoreWithZapretBrokerLocked(t.Context(), true, func() bool { return true }, call)
			}
			if err := start(); !errors.Is(err, outbounds.ErrZapretPacketPathUnqualified) || batch == "" || core.IsRunning() {
				t.Fatalf("selected ON path must fail without starting Core: batch=%q err=%v", batch, err)
			}
			if err := db.First(&row, row.Id).Error; err != nil || string(row.Options) != enabled {
				t.Fatalf("failed start changed the saved binding: %v", err)
			}
			row.Options = json.RawMessage(strings.Replace(enabled, `"enabled":true`, `"enabled":false`, 1))
			if err := db.Save(&row).Error; err != nil {
				t.Fatal(err)
			}
			if tc.uncertain {
				if err := start(); !errors.Is(err, io.ErrUnexpectedEOF) || core.IsRunning() || s.Runtime.zapretBatch != batch || releases != 2 {
					t.Fatalf("OFF cannot bypass unknown retirement: releases=%d err=%v", releases, err)
				}
				confirmRetirement = true
			}
			if err := start(); err != nil || !core.IsRunning() || s.Runtime.zapretBatch != "" {
				t.Fatalf("explicit OFF should start Core after safe retirement: %v", err)
			}
			if !tc.uncertain && releases != 0 {
				t.Fatalf("undispatched batch triggered %d releases", releases)
			}
		})
	}
}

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
