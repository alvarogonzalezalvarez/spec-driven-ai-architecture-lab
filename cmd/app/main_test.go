package main

import (
	"bytes"
	"strings"
	"testing"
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

func TestApp_AC11_MigrateWithoutDSNFailsWithAClearMessage(t *testing.T) {
	code, _, stderr := runApp(t, nil, "migrate", "up")
	if code == 0 {
		t.Fatal("exit code 0, want non-zero")
	}
	if !strings.Contains(stderr, "MIGRATE_DATABASE_URL is required") {
		t.Errorf("stderr = %q, want a message naming MIGRATE_DATABASE_URL", stderr)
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
		"no command":      nil,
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
