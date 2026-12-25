// Package config reads the 12-factor configuration from the environment.
//
// Errors name the variable that is wrong and never echo a value, so a DSN or a
// password cannot end up in an error message or a log.
package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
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
	// PublicBaseURL is the public origin of the app, without a trailing slash.
	PublicBaseURL string
	// CookieKey and CodeHMACKey are 32-byte keys in base64. Like the DSNs they
	// are secrets and are never printed.
	CookieKey   string
	CodeHMACKey string
	// LogLevel is the slog level.
	LogLevel slog.Level
}

const (
	defaultHTTPAddr = ":8080"
	keyBytes        = 32
)

// The development-only keys that compose.yaml sets by default. They are public,
// so `serve` refuses them for any origin that is not loopback (spec 02, AC-12).
var devKeys = [][]byte{
	bytes.Repeat([]byte{0x00}, keyBytes),
	bytes.Repeat([]byte{0x55}, keyBytes),
}

// Load reads the configuration through getenv (os.Getenv in production). It
// validates only what every command needs; per-command requirements are
// checked by RequireServe and RequireMigrate.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		HTTPAddr:           getenv("HTTP_ADDR"),
		DatabaseURL:        getenv("DATABASE_URL"),
		MigrateDatabaseURL: getenv("MIGRATE_DATABASE_URL"),
		PublicBaseURL:      strings.TrimSuffix(getenv("PUBLIC_BASE_URL"), "/"),
		CookieKey:          getenv("COOKIE_KEY"),
		CodeHMACKey:        getenv("CODE_HMAC_KEY"),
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
	loopback, err := c.publicOrigin()
	if err != nil {
		return err
	}
	for _, k := range []struct{ name, value string }{
		{"COOKIE_KEY", c.CookieKey},
		{"CODE_HMAC_KEY", c.CodeHMACKey},
	} {
		if err := checkKey(k.name, k.value, loopback); err != nil {
			return err
		}
	}
	return nil
}

// RequirePublicBaseURL checks PUBLIC_BASE_URL alone, for the commands that
// print links.
func (c Config) RequirePublicBaseURL() error {
	_, err := c.publicOrigin()
	return err
}

// publicOrigin validates PUBLIC_BASE_URL and reports whether its host is
// loopback. No error wraps the parser's, which quotes the value.
func (c Config) publicOrigin() (loopback bool, err error) {
	if c.PublicBaseURL == "" {
		return false, errors.New("PUBLIC_BASE_URL is required")
	}
	invalid := errors.New("PUBLIC_BASE_URL must be an origin: https://host[:port], or http for a loopback host")
	u, err := url.Parse(c.PublicBaseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" ||
		strings.ContainsAny(c.PublicBaseURL, "?#") {
		return false, invalid
	}
	// url.Parse accepts an empty port and any number as one.
	if strings.HasSuffix(u.Host, ":") {
		return false, invalid
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return false, invalid
		}
	}
	ip := net.ParseIP(u.Hostname())
	loopback = u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	if u.Scheme != "https" && (u.Scheme != "http" || !loopback) {
		return false, invalid
	}
	return loopback, nil
}

func checkKey(name, value string, loopback bool) error {
	if value == "" {
		return fmt.Errorf("%s is required", name)
	}
	key, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(key) != keyBytes {
		return fmt.Errorf("%s must be %d bytes in base64", name, keyBytes)
	}
	for _, dev := range devKeys {
		if !loopback && bytes.Equal(key, dev) {
			return fmt.Errorf("%s is a development key: it is only allowed with a loopback PUBLIC_BASE_URL", name)
		}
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

// String implements fmt.Stringer (%v, %+v, %s) and never includes the DSNs or
// the keys.
func (c Config) String() string {
	return fmt.Sprintf("config{http_addr=%q log_level=%s database_url_set=%t migrate_database_url_set=%t "+
		"public_base_url_set=%t cookie_key_set=%t code_hmac_key_set=%t}",
		c.HTTPAddr, c.LogLevel, c.DatabaseURL != "", c.MigrateDatabaseURL != "",
		c.PublicBaseURL != "", c.CookieKey != "", c.CodeHMACKey != "")
}

// GoString implements fmt.GoStringer (%#v) with the same redaction as String.
func (c Config) GoString() string { return c.String() }

// LogValue implements slog.LogValuer, so logging a Config never leaks a DSN or
// a key.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("http_addr", c.HTTPAddr),
		slog.String("log_level", c.LogLevel.String()),
		slog.Bool("database_url_set", c.DatabaseURL != ""),
		slog.Bool("migrate_database_url_set", c.MigrateDatabaseURL != ""),
		slog.Bool("public_base_url_set", c.PublicBaseURL != ""),
		slog.Bool("cookie_key_set", c.CookieKey != ""),
		slog.Bool("code_hmac_key_set", c.CodeHMACKey != ""),
	)
}
