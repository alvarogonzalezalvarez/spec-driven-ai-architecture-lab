package config_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/config"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestConfig_Defaults(t *testing.T) {
	cfg, err := config.Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPAddr != ":8080" || cfg.LogLevel != slog.LevelInfo {
		t.Fatalf("defaults = %q, %v; want :8080, info", cfg.HTTPAddr, cfg.LogLevel)
	}
}

func TestConfig_AC11_MissingDSNsFailWithoutEchoingValues(t *testing.T) {
	cfg, err := config.Load(env(map[string]string{}))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.RequireServe(); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Errorf("RequireServe() = %v, want an error naming DATABASE_URL", err)
	}
	if err := cfg.RequireMigrate(); err == nil || !strings.Contains(err.Error(), "MIGRATE_DATABASE_URL") {
		t.Errorf("RequireMigrate() = %v, want an error naming MIGRATE_DATABASE_URL", err)
	}
}

func TestConfig_InvalidLogLevelDoesNotEchoValue(t *testing.T) {
	_, err := config.Load(env(map[string]string{"LOG_LEVEL": "s3cr3t-level"}))
	if err == nil {
		t.Fatal("want an error for an unknown LOG_LEVEL")
	}
	if strings.Contains(err.Error(), "s3cr3t-level") {
		t.Errorf("error echoes the value: %v", err)
	}
}

func TestConfig_AC11_LoggingAndPrintingNeverShowDSNPasswords(t *testing.T) {
	const secret = "hunter2-do-not-log"
	cfg, err := config.Load(env(map[string]string{
		"DATABASE_URL":         "postgres://giftlist_app:" + secret + "@db:5432/giftlist",
		"MIGRATE_DATABASE_URL": "postgres://giftlist_owner:" + secret + "@db:5432/giftlist",
		"LOG_LEVEL":            "debug",
	}))
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	logger.Debug("starting", "config", cfg)
	out.WriteString(cfg.String())
	_, _ = fmt.Fprintf(&out, "%v %+v %s %#v", cfg, cfg, cfg, cfg)

	if strings.Contains(out.String(), secret) {
		t.Errorf("DSN password leaked: %s", out.String())
	}
}
