// Package health implements giftlist.health.v1.HealthService.
package health

import (
	"context"
	"log/slog"
	"time"

	"connectrpc.com/connect"

	healthv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/health/v1"
)

// PingTimeout bounds the database ping. Check answers within ResponseBound, so
// a slow database reads as NOT_SERVING, never as a client timeout (spec 01,
// AC-06: the healthcheck client waits 5 s).
const (
	PingTimeout   = 2 * time.Second
	ResponseBound = 3 * time.Second
)

// Pinger checks that the database answers.
type Pinger interface {
	Ping(ctx context.Context) error
}

// PingerFunc adapts a function to Pinger.
type PingerFunc func(ctx context.Context) error

// Ping calls f.
func (f PingerFunc) Ping(ctx context.Context) error { return f(ctx) }

// Service answers Check. The RPC is public: it carries no owner data and no
// claim data (ADR-004), only two serving statuses.
type Service struct {
	pinger Pinger
	logger *slog.Logger
}

// NewService returns a Service that pings the database through pinger.
func NewService(pinger Pinger, logger *slog.Logger) *Service {
	return &Service{pinger: pinger, logger: logger}
}

// Check reports the process and database status. A database failure is not an
// RPC error: the transport answers OK and both statuses are NOT_SERVING.
//
// On a ping failure nothing about the error is returned or logged: the text
// can carry the host, the user or the DSN (spec 01, section 3).
func (s *Service) Check(
	ctx context.Context,
	_ *connect.Request[healthv1.CheckRequest],
) (*connect.Response[healthv1.CheckResponse], error) {
	status := healthv1.ServingStatus_SERVING_STATUS_SERVING
	if err := s.ping(ctx); err != nil {
		s.logger.WarnContext(ctx, "database ping failed")
		status = healthv1.ServingStatus_SERVING_STATUS_NOT_SERVING
	}
	return connect.NewResponse(&healthv1.CheckResponse{Status: status, Database: status}), nil
}

// ping runs the pinger in its own goroutine so that the answer is bounded by
// PingTimeout even if the pinger ignores its context.
//
// The result channel is buffered, so the goroutine never blocks on exit. A
// pinger that never returns still keeps its goroutine, one per call, for as long
// as it ignores its context: real pingers must honour the context. The sqlc
// Ping on pgxpool does, for both acquiring a connection and the query.
func (s *Service) ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, PingTimeout)
	defer cancel()

	done := make(chan error, 1) // buffered: the goroutine never blocks on exit
	go func() { done <- s.pinger.Ping(ctx) }()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
