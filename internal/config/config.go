// Package config reads the 12-factor configuration from the environment.
//
// Errors name the variable that is wrong and never echo a value, so a DSN or a
// password cannot end up in an error message or a log.
package config

import (
	"errors"
	"fmt"
	"log/slog"
)

// Config is the process configuration. DSNs are plain strings; String,
// GoString and LogValue print only whether they are set, so formatting or
// logging a Config does not leak them.
type Config struct {
	// HTTPAddr is the listen address of `serve` and the target of `healthcheck`.
	HTTPAddr string
	// DatabaseURL is the DSN of the runtime role giftlist_app (`serve`).
	DatabaseURL string
	// MigrateDatabaseURL is the DSN of the owner role giftlist_owner (`migrate`).
	MigrateDatabaseURL string
	// LogLevel is the slog level.
	LogLevel slog.Level
}

const defaultHTTPAddr = ":8080"

// Load reads the configuration through getenv (os.Getenv in production). It
// validates only what every command needs; per-command requirements are
// checked by RequireServe and RequireMigrate.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		HTTPAddr:           getenv("HTTP_ADDR"),
		DatabaseURL:        getenv("DATABASE_URL"),
		MigrateDatabaseURL: getenv("MIGRATE_DATABASE_URL"),
	}
	if cfg.HTTPAddr == "" {
		cfg.HTTPAddr = defaultHTTPAddr
	}

	switch getenv("LOG_LEVEL") {
	case "", "info":
		cfg.LogLevel = slog.LevelInfo
	case "debug":
		cfg.LogLevel = slog.LevelDebug
	case "warn":
		cfg.LogLevel = slog.LevelWarn
	case "error":
		cfg.LogLevel = slog.LevelError
	default:
		return Config{}, errors.New("LOG_LEVEL must be one of: debug, info, warn, error")
	}
	return cfg, nil
}

// RequireServe checks what `serve` needs.
func (c Config) RequireServe() error {
	if c.DatabaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	return nil
}

// RequireMigrate checks what `migrate` needs.
func (c Config) RequireMigrate() error {
	if c.MigrateDatabaseURL == "" {
		return errors.New("MIGRATE_DATABASE_URL is required")
	}
	return nil
}

// String implements fmt.Stringer (%v, %+v, %s) and never includes the DSNs.
func (c Config) String() string {
	return fmt.Sprintf("config{http_addr=%q log_level=%s database_url_set=%t migrate_database_url_set=%t}",
		c.HTTPAddr, c.LogLevel, c.DatabaseURL != "", c.MigrateDatabaseURL != "")
}

// GoString implements fmt.GoStringer (%#v) with the same redaction as String.
func (c Config) GoString() string { return c.String() }

// LogValue implements slog.LogValuer, so logging a Config never leaks a DSN.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("http_addr", c.HTTPAddr),
		slog.String("log_level", c.LogLevel.String()),
		slog.Bool("database_url_set", c.DatabaseURL != ""),
		slog.Bool("migrate_database_url_set", c.MigrateDatabaseURL != ""),
	)
}
