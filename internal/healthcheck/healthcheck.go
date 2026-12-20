// Package healthcheck is the client behind `app healthcheck`. The distroless
// image has no shell and no curl, so Compose uses the binary itself as the
// container healthcheck (spec 01, CLI).
package healthcheck

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"connectrpc.com/connect"

	healthv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/health/v1"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/health/v1/healthv1connect"
)

// Timeout is the client timeout. It is above the 3 s response bound of
// HealthService.Check, so a slow database yields a NOT_SERVING answer and not
// a client timeout (spec 01, AC-06).
const Timeout = 5 * time.Second

// ErrNotServing means the server answered and reported that it, or its
// database, is not serving.
var ErrNotServing = errors.New("not serving")

// LocalURL returns the base URL of the local server for a listen address such
// as ":8080" or "0.0.0.0:8080".
func LocalURL(listenAddr string) (string, error) {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return "", errors.New("HTTP_ADDR is not a host:port address")
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port), nil
}

// Check calls HealthService.Check at baseURL. It returns nil only when both
// statuses are SERVING, and an error wrapping ErrNotServing when the server
// answered with anything else.
func Check(ctx context.Context, baseURL string, client connect.HTTPClient) error {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()

	if client == nil {
		client = http.DefaultClient
	}
	c := healthv1connect.NewHealthServiceClient(client, baseURL, connect.WithProtoJSON())
	res, err := c.Check(ctx, connect.NewRequest(&healthv1.CheckRequest{}))
	if err != nil {
		return fmt.Errorf("health check request failed: %w", err)
	}

	got := res.Msg
	if got.GetStatus() != healthv1.ServingStatus_SERVING_STATUS_SERVING ||
		got.GetDatabase() != healthv1.ServingStatus_SERVING_STATUS_SERVING {
		return fmt.Errorf("%w: status=%s database=%s", ErrNotServing, got.GetStatus(), got.GetDatabase())
	}
	return nil
}
