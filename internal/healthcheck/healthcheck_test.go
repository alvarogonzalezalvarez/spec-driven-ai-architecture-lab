package healthcheck_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/health"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/healthcheck"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/server"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/web"
)

func startServer(t *testing.T, p health.Pinger) string {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(server.NewHandler(server.Deps{
		Health: health.NewService(p, logger),
		Static: web.Dist(),
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

func TestHealthcheck_AC05_ServingExitsClean(t *testing.T) {
	url := startServer(t, health.PingerFunc(func(context.Context) error { return nil }))

	if err := healthcheck.Check(t.Context(), url, nil); err != nil {
		t.Fatalf("Check() = %v, want nil", err)
	}
}

func TestHealthcheck_AC06_FailingDatabaseIsNotServing(t *testing.T) {
	url := startServer(t, health.PingerFunc(func(context.Context) error { return errors.New("down") }))

	err := healthcheck.Check(t.Context(), url, nil)
	if !errors.Is(err, healthcheck.ErrNotServing) {
		t.Fatalf("Check() = %v, want ErrNotServing", err)
	}
}

// The slow database case end to end: the failure must be the NOT_SERVING
// answer, not the client giving up, because the client timeout (5 s) is above
// the response bound of Check (3 s).
func TestHealthcheck_AC06_SlowDatabaseIsNotServingNotAClientTimeout(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	url := startServer(t, health.PingerFunc(func(context.Context) error {
		<-release
		return nil
	}))

	start := time.Now()
	err := healthcheck.Check(t.Context(), url, nil)
	elapsed := time.Since(start)

	if !errors.Is(err, healthcheck.ErrNotServing) {
		t.Fatalf("Check() = %v, want ErrNotServing", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Check() failed with a client timeout: %v", err)
	}
	if elapsed >= healthcheck.Timeout {
		t.Fatalf("took %v, want less than the client timeout %v", elapsed, healthcheck.Timeout)
	}
}

func TestHealthcheck_LocalURL(t *testing.T) {
	for addr, want := range map[string]string{
		":8080":          "http://127.0.0.1:8080",
		"0.0.0.0:9000":   "http://127.0.0.1:9000",
		"[::]:9000":      "http://127.0.0.1:9000",
		"127.0.0.1:8081": "http://127.0.0.1:8081",
		"localhost:8082": "http://localhost:8082",
	} {
		got, err := healthcheck.LocalURL(addr)
		if err != nil || got != want {
			t.Errorf("LocalURL(%q) = %q, %v; want %q", addr, got, err, want)
		}
	}
	if _, err := healthcheck.LocalURL("not-an-address"); err == nil {
		t.Error("LocalURL(\"not-an-address\") = nil error, want an error")
	}
}
