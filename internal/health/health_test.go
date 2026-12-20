package health_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	healthv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/health/v1"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/health"
)

func newService(p health.Pinger) (*health.Service, *bytes.Buffer) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return health.NewService(p, logger), &logs
}

func check(t *testing.T, s *health.Service) *healthv1.CheckResponse {
	t.Helper()
	res, err := s.Check(context.Background(), connect.NewRequest(&healthv1.CheckRequest{}))
	if err != nil {
		t.Fatalf("Check() returned an RPC error %v; a database failure must not be one", err)
	}
	return res.Msg
}

func TestHealth_AC05_ServingWithDatabase(t *testing.T) {
	s, _ := newService(health.PingerFunc(func(context.Context) error { return nil }))

	got := check(t, s)
	if got.GetStatus() != healthv1.ServingStatus_SERVING_STATUS_SERVING ||
		got.GetDatabase() != healthv1.ServingStatus_SERVING_STATUS_SERVING {
		t.Fatalf("got status=%v database=%v, want SERVING for both", got.GetStatus(), got.GetDatabase())
	}
}

func TestHealth_AC06_DatabaseErrorIsNotServingAndLeaksNothing(t *testing.T) {
	const detail = "dial tcp db-host-7.internal:5432: password authentication failed for user giftlist_app"
	s, logs := newService(health.PingerFunc(func(context.Context) error { return errors.New(detail) }))

	got := check(t, s)
	if got.GetStatus() != healthv1.ServingStatus_SERVING_STATUS_NOT_SERVING ||
		got.GetDatabase() != healthv1.ServingStatus_SERVING_STATUS_NOT_SERVING {
		t.Fatalf("got status=%v database=%v, want NOT_SERVING for both", got.GetStatus(), got.GetDatabase())
	}
	for _, s := range []string{"db-host-7", "giftlist_app", "password", "5432"} {
		if strings.Contains(logs.String(), s) {
			t.Errorf("log leaks %q: %s", s, logs.String())
		}
	}
	if logs.Len() == 0 {
		t.Error("a failed ping should still be logged, with a fixed message")
	}
}

func TestHealth_AC06_SlowDatabaseAnswersWithinTheBound(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	// Ignores its context on purpose: the answer must be bounded by Check itself.
	s, _ := newService(health.PingerFunc(func(context.Context) error {
		<-release
		return nil
	}))

	start := time.Now()
	got := check(t, s)
	elapsed := time.Since(start)

	if got.GetStatus() != healthv1.ServingStatus_SERVING_STATUS_NOT_SERVING ||
		got.GetDatabase() != healthv1.ServingStatus_SERVING_STATUS_NOT_SERVING {
		t.Fatalf("got status=%v database=%v, want NOT_SERVING for both", got.GetStatus(), got.GetDatabase())
	}
	if elapsed < health.PingTimeout || elapsed >= health.ResponseBound {
		t.Fatalf("answered after %v, want between %v (ping timeout) and %v (response bound)",
			elapsed, health.PingTimeout, health.ResponseBound)
	}
}
