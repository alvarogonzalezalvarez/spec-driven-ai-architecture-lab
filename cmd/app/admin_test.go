package main

import (
	"strings"
	"testing"
)

func TestApp_02AC10_BootstrapUsageErrors(t *testing.T) {
	for name, args := range map[string][]string{
		"no verb":       {"admin"},
		"unknown verb":  {"admin", "create-user"},
		"no family":     {"admin", "bootstrap"},
		"blank family":  {"admin", "bootstrap", "--family", "  "},
		"control chars": {"admin", "bootstrap", "--family", "a\nb"},
		"unknown flag":  {"admin", "bootstrap", "--password", "x"},
		"extra args":    {"admin", "bootstrap", "--family", "a", "b"},
	} {
		code, stdout, stderr := runApp(t, nil, args...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "usage:") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want 2 and the usage line", name, code, stdout, stderr)
		}
	}
}

func TestApp_02AC10_BootstrapNamesWhatIsMissingAndNeverPrintsTheDSN(t *testing.T) {
	const marker = "SECRETPW"
	dsn := "postgres://giftlist_owner:" + marker + "@127.0.0.1:1/db?sslmode=disable"
	for name, tc := range map[string]struct {
		vars map[string]string
		want string
	}{
		"no DSN":    {map[string]string{}, "MIGRATE_DATABASE_URL is required"},
		"no origin": {map[string]string{"MIGRATE_DATABASE_URL": dsn}, "PUBLIC_BASE_URL is required"},
		"no database": {
			map[string]string{"MIGRATE_DATABASE_URL": dsn, "PUBLIC_BASE_URL": "http://localhost:8080"},
			"cannot connect to the database",
		},
	} {
		code, stdout, stderr := runApp(t, tc.vars, "admin", "bootstrap", "--family", "f")
		if code != 1 || stdout != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want 1 and %q", name, code, stdout, stderr, tc.want)
		}
		if strings.Contains(stderr, marker) || strings.Contains(stderr, "giftlist_owner") {
			t.Errorf("%s: stderr leaks the DSN: %s", name, stderr)
		}
	}
}
