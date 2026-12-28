package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/health"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/server"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/web"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func runApp(t *testing.T, vars map[string]string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(args, env(vars), &out, &errOut)
	return code, out.String(), errOut.String()
}

// serveVars adds the other variables `serve` requires (spec 02, AC-12).
func serveVars(vars map[string]string) map[string]string {
	vars["PUBLIC_BASE_URL"] = "http://localhost:8080"
	vars["COOKIE_KEY"] = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("c"), 32))
	vars["CODE_HMAC_KEY"] = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("h"), 32))
	// Nothing listens there: no test here sends mail.
	vars["SMTP_ADDR"] = "127.0.0.1:1"
	vars["SMTP_FROM"] = "no-reply@localhost"
	return vars
}

func TestApp_02AC12_ServeWithoutAKeyExitsNamingIt(t *testing.T) {
	vars := serveVars(map[string]string{"DATABASE_URL": "postgres://giftlist_app@127.0.0.1:1/db"})
	delete(vars, "COOKIE_KEY")
	code, _, stderr := runApp(t, vars, "serve")
	if code == 0 || !strings.Contains(stderr, "COOKIE_KEY is required") {
		t.Fatalf("exit code = %d, stderr = %q; want non-zero naming COOKIE_KEY", code, stderr)
	}
}

func TestApp_AC11_MigrateWithoutDSNFailsWithAClearMessage(t *testing.T) {
	code, _, stderr := runApp(t, nil, "migrate", "up")
	if code == 0 {
		t.Fatal("exit code 0, want non-zero")
	}
	if !strings.Contains(stderr, "MIGRATE_DATABASE_URL is required") {
		t.Errorf("stderr = %q, want a message naming MIGRATE_DATABASE_URL", stderr)
	}
}

func TestApp_AC11_ServeWithoutDSNFailsWithAClearMessage(t *testing.T) {
	// "serve" is the default command, so no arguments must behave the same.
	for _, args := range [][]string{nil, {"serve"}} {
		code, _, stderr := runApp(t, nil, args...)
		if code == 0 {
			t.Errorf("args %v: exit code 0, want non-zero", args)
		}
		if !strings.Contains(stderr, "DATABASE_URL is required") {
			t.Errorf("args %v: stderr = %q, want a message naming DATABASE_URL", args, stderr)
		}
	}
}

func TestApp_AC11_ServeWithAnInvalidDSNNeverPrintsIt(t *testing.T) {
	const marker = "SECRETPW"
	code, stdout, stderr := runApp(t, serveVars(map[string]string{
		"DATABASE_URL": "postgres://giftlist_app:" + marker + "@127.0.0.1:not-a-port/db",
		"LOG_LEVEL":    "debug",
	}), "serve")
	if code == 0 {
		t.Fatal("exit code 0, want non-zero")
	}
	// The failure must come from the DSN, not from another variable.
	if !strings.Contains(stderr, "DATABASE_URL is not a valid connection string") {
		t.Fatalf("serve never reached the DSN: %s", stderr)
	}
	for _, s := range []string{marker, "127.0.0.1", "giftlist_app"} {
		if strings.Contains(stdout+stderr, s) {
			t.Errorf("output leaks %q:\nstdout=%s\nstderr=%s", s, stdout, stderr)
		}
	}
}

// healthcheck against a real server: exit 0 when serving, 1 when the database
// is not (spec 01, AC-06).
func TestApp_AC06_HealthcheckExitCodes(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for name, tc := range map[string]struct {
		pingErr error
		want    int
	}{
		"serving":     {nil, 0},
		"not serving": {errors.New("down"), 1},
	} {
		t.Run(name, func(t *testing.T) {
			ts := httptest.NewServer(server.NewHandler(server.Deps{
				Health: health.NewService(health.PingerFunc(func(context.Context) error { return tc.pingErr }), logger),
				Static: web.Dist(),
			}))
			defer ts.Close()

			code, stdout, stderr := runApp(t, map[string]string{"HTTP_ADDR": strings.TrimPrefix(ts.URL, "http://")}, "healthcheck")
			if code != tc.want {
				t.Fatalf("exit code = %d, want %d (stdout=%q stderr=%q)", code, tc.want, stdout, stderr)
			}
			if tc.want == 1 && !strings.Contains(stderr, "not serving") {
				t.Errorf("stderr = %q, want the NOT_SERVING reason, not a transport error", stderr)
			}
		})
	}
}

func TestApp_HealthcheckWithNoServerFails(t *testing.T) {
	code, _, stderr := runApp(t, map[string]string{"HTTP_ADDR": "127.0.0.1:1"}, "healthcheck")
	if code != 1 || !strings.Contains(stderr, "unhealthy") {
		t.Fatalf("exit code = %d, stderr = %q; want 1 and an 'unhealthy' message", code, stderr)
	}
}

// The SIGTERM wiring of run, end to end and without Docker: the pool is lazy,
// so serve starts with the database unreachable. The signal is sent only after
// serve logged that it listens, so its handler is installed and the test cannot
// race it (and cannot kill the test process).
func TestApp_AC10_SigtermStopsServeWithExitZero(t *testing.T) {
	_, terminate := startServe(t, serveVars(map[string]string{
		"DATABASE_URL": "postgres://giftlist_app@127.0.0.1:1/db?sslmode=disable",
		"HTTP_ADDR":    "127.0.0.1:0",
	}))

	start := time.Now()
	if code := terminate(); code != 0 {
		t.Fatalf("exit code = %d, want 0 after SIGTERM", code)
	}
	if elapsed := time.Since(start); elapsed >= server.ShutdownTimeout {
		t.Fatalf("shutdown took %v, want less than %v", elapsed, server.ShutdownTimeout)
	}
}

func TestApp_AC11_MigrateFailureNeverPrintsTheDSN(t *testing.T) {
	// Debug level on purpose: it is the most verbose logging the app has.
	const marker = "SECRETPW"
	code, stdout, stderr := runApp(t, map[string]string{
		"MIGRATE_DATABASE_URL": "postgres://giftlist_owner:" + marker + "@127.0.0.1:1/db?sslmode=disable",
		"LOG_LEVEL":            "debug",
	}, "migrate", "up")
	if code == 0 {
		t.Fatal("exit code 0, want non-zero (nothing listens on port 1)")
	}
	for _, s := range []string{marker, "127.0.0.1", "giftlist_owner"} {
		if strings.Contains(stdout+stderr, s) {
			t.Errorf("output leaks %q:\nstdout=%s\nstderr=%s", s, stdout, stderr)
		}
	}
}

func TestApp_UsageErrors(t *testing.T) {
	for name, args := range map[string][]string{
		"unknown command": {"frobnicate"},
		"migrate no verb": {"migrate"},
	} {
		t.Run(name, func(t *testing.T) {
			code, _, stderr := runApp(t, nil, args...)
			if code != 2 {
				t.Errorf("exit code = %d, want 2", code)
			}
			if !strings.Contains(stderr, "usage:") {
				t.Errorf("stderr = %q, want the usage line", stderr)
			}
		})
	}
}

func TestApp_InvalidLogLevelFailsWithoutEchoingIt(t *testing.T) {
	code, _, stderr := runApp(t, map[string]string{"LOG_LEVEL": "loud-s3cret"}, "migrate", "up")
	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if strings.Contains(stderr, "loud-s3cret") {
		t.Errorf("stderr echoes the value: %s", stderr)
	}
}
