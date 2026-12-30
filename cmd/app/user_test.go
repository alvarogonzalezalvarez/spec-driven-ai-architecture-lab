package main

import (
	"strings"
	"testing"
)

const someUser = "0190a000-0000-7000-8000-000000000001"

func TestApp_02AC61_02AC63_UserUsageErrors(t *testing.T) {
	for name, args := range map[string][]string{
		"no verb":            {"user"},
		"unknown verb":       {"user", "create"},
		"list with args":     {"user", "list", "x"},
		"disable without id": {"user", "disable"},
		"bad id":             {"user", "delete", "--user", "ann@example.com"},
		"extra args":         {"user", "enable", "--user", someUser, "x"},
		"all for disable":    {"user", "disable", "--all"},
		"sessions alone":     {"user", "sessions"},
		"sessions no target": {"user", "sessions", "end"},
		"both targets":       {"user", "sessions", "end", "--all", "--user", someUser},
		"recover no remove":  {"user", "recover", "--user", someUser, "--email", "a@example.com"},
		"recover bad remove": {"user", "recover", "--user", someUser, "--remove", "x", "--email", "a@example.com"},
		"recover no email":   {"user", "recover", "--user", someUser, "--remove", "all"},
	} {
		code, stdout, stderr := runApp(t, nil, args...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "usage:") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want 2 and the usage line", name, code, stdout, stderr)
		}
	}
}

func TestApp_02AC61_UserCommandsNeverPrintTheDSN(t *testing.T) {
	const marker = "SECRETPW"
	dsn := "postgres://giftlist_owner:" + marker + "@127.0.0.1:1/db?sslmode=disable"
	for name, tc := range map[string]struct {
		vars map[string]string
		want string
	}{
		"no DSN":      {map[string]string{}, "MIGRATE_DATABASE_URL is required"},
		"no database": {map[string]string{"MIGRATE_DATABASE_URL": dsn}, "cannot connect to the database"},
	} {
		code, stdout, stderr := runApp(t, tc.vars, "user", "list")
		if code != 1 || stdout != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want 1 and %q", name, code, stdout, stderr, tc.want)
		}
		if strings.Contains(stderr, marker) || strings.Contains(stderr, "giftlist_owner") {
			t.Errorf("%s: stderr leaks the DSN: %s", name, stderr)
		}
	}
}
