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
	"net/mail"
	"net/netip"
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
	// SMTPAddr is the host:port of the mail relay and SMTPFrom the sender of
	// every email. Username and password are optional, and go together.
	SMTPAddr     string
	SMTPUsername string
	SMTPPassword string
	SMTPFrom     string
	// SMTPAllowPlaintext is "true" only for local development; otherwise the
	// relay must offer STARTTLS.
	SMTPAllowPlaintext string
	// TrustedProxyCIDR holds the peers whose CF-Connecting-IP is trusted; empty
	// ignores the header.
	TrustedProxyCIDR string
	// GoogleClientID and GoogleClientSecret are optional and go together;
	// without them Google sign-in is off. The secret is never printed.
	GoogleClientID     string
	GoogleClientSecret string
	// OIDCIssuer is where Google sign-in discovers its provider. Only test
	// setups change it from GoogleIssuer.
	OIDCIssuer string
	// LogLevel is the slog level.
	LogLevel slog.Level
}

const (
	defaultHTTPAddr = ":8080"
	keyBytes        = 32
)

// GoogleIssuer is the default of OIDC_ISSUER, and the only value that `serve`
// accepts with a public origin that is not loopback (spec 02, AC-31).
const GoogleIssuer = "https://accounts.google.com"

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
		SMTPAddr:           getenv("SMTP_ADDR"),
		SMTPUsername:       getenv("SMTP_USERNAME"),
		SMTPPassword:       getenv("SMTP_PASSWORD"),
		SMTPFrom:           getenv("SMTP_FROM"),
		SMTPAllowPlaintext: getenv("SMTP_ALLOW_PLAINTEXT"),
		TrustedProxyCIDR:   getenv("TRUSTED_PROXY_CIDR"),
		GoogleClientID:     getenv("GOOGLE_CLIENT_ID"),
		GoogleClientSecret: getenv("GOOGLE_CLIENT_SECRET"),
		OIDCIssuer:         getenv("OIDC_ISSUER"),
	}
	if cfg.OIDCIssuer == "" {
		cfg.OIDCIssuer = GoogleIssuer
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
	if err := c.checkMail(loopback); err != nil {
		return err
	}
	if err := c.checkGoogle(loopback); err != nil {
		return err
	}
	if c.TrustedProxyCIDR != "" && !c.TrustedProxy().IsValid() {
		return errors.New("TRUSTED_PROXY_CIDR must be a prefix, such as 172.20.0.0/16")
	}
	return nil
}

// checkMail validates the SMTP_* variables.
func (c Config) checkMail(loopback bool) error {
	if c.SMTPAddr == "" {
		return errors.New("SMTP_ADDR is required")
	}
	host, port, err := net.SplitHostPort(c.SMTPAddr)
	if n, portErr := strconv.Atoi(port); err != nil || portErr != nil || host == "" || n < 1 || n > 65535 {
		return errors.New("SMTP_ADDR must be host:port")
	}
	if c.SMTPFrom == "" {
		return errors.New("SMTP_FROM is required")
	}
	if _, err := mail.ParseAddress(c.SMTPFrom); err != nil {
		return errors.New("SMTP_FROM must be one email address")
	}
	if c.SMTPUsername == "" && c.SMTPPassword != "" {
		return errors.New("SMTP_USERNAME is required with SMTP_PASSWORD")
	}
	if c.SMTPPassword == "" && c.SMTPUsername != "" {
		return errors.New("SMTP_PASSWORD is required with SMTP_USERNAME")
	}
	switch c.SMTPAllowPlaintext {
	case "", "false":
	case "true":
		if !loopback {
			return errors.New("SMTP_ALLOW_PLAINTEXT=true is only allowed with a loopback PUBLIC_BASE_URL")
		}
	default:
		return errors.New("SMTP_ALLOW_PLAINTEXT must be true or false")
	}
	return nil
}

// checkGoogle validates the GOOGLE_* variables and OIDC_ISSUER. The issuer is
// checked even when Google sign-in is off.
func (c Config) checkGoogle(loopback bool) error {
	if c.GoogleClientID == "" && c.GoogleClientSecret != "" {
		return errors.New("GOOGLE_CLIENT_ID is required with GOOGLE_CLIENT_SECRET")
	}
	if c.GoogleClientSecret == "" && c.GoogleClientID != "" {
		return errors.New("GOOGLE_CLIENT_SECRET is required with GOOGLE_CLIENT_ID")
	}
	if c.OIDCIssuer == GoogleIssuer {
		return nil
	}
	if !loopback {
		return errors.New("OIDC_ISSUER can only be changed with a loopback PUBLIC_BASE_URL")
	}
	// No error wraps the parser's, which quotes the value.
	u, err := url.Parse(c.OIDCIssuer)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" ||
		!validPort(u) || u.User != nil || strings.ContainsAny(c.OIDCIssuer, "?#") {
		return errors.New("OIDC_ISSUER must be an http or https URL without query or fragment")
	}
	return nil
}

// GoogleEnabled reports whether Google sign-in is configured; RequireServe has
// checked that the client ID and secret go together.
func (c Config) GoogleEnabled() bool { return c.GoogleClientID != "" && c.GoogleClientSecret != "" }

// CookieKeyBytes is COOKIE_KEY decoded; RequireServe has checked it.
func (c Config) CookieKeyBytes() []byte {
	key, _ := base64.StdEncoding.DecodeString(c.CookieKey)
	return key
}

// CodeHMACKeyBytes is CODE_HMAC_KEY decoded; RequireServe has checked it.
func (c Config) CodeHMACKeyBytes() []byte {
	key, _ := base64.StdEncoding.DecodeString(c.CodeHMACKey)
	return key
}

// AllowPlaintextMail reports whether mail may be sent without STARTTLS.
func (c Config) AllowPlaintextMail() bool { return c.SMTPAllowPlaintext == "true" }

// TrustedProxy is TRUSTED_PROXY_CIDR as a prefix; the zero value, which
// contains no address, when it is empty or malformed.
func (c Config) TrustedProxy() netip.Prefix {
	prefix, err := netip.ParsePrefix(c.TrustedProxyCIDR)
	if err != nil {
		return netip.Prefix{}
	}
	// Peers are compared as IPv4 when they arrive mapped into IPv6, so a
	// mapped prefix has to be IPv4 too. One that reaches beyond the mapped
	// range names no set of IPv4 peers, so it is refused.
	if addr := prefix.Addr(); addr.Is4In6() {
		if prefix.Bits() < 96 {
			return netip.Prefix{}
		}
		prefix = netip.PrefixFrom(addr.Unmap(), prefix.Bits()-96)
	}
	return prefix.Masked()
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
	if !validPort(u) {
		return false, invalid
	}
	ip := net.ParseIP(u.Hostname())
	loopback = u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	if u.Scheme != "https" && (u.Scheme != "http" || !loopback) {
		return false, invalid
	}
	return loopback, nil
}

// validPort reports whether u has no port or a usable one: url.Parse accepts an
// empty port and any number as one.
func validPort(u *url.URL) bool {
	if strings.HasSuffix(u.Host, ":") {
		return false
	}
	port := u.Port()
	if port == "" {
		return true
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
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

// String implements fmt.Stringer (%v, %+v, %s) and never includes the DSNs,
// the keys, the mail settings or the Google settings.
func (c Config) String() string {
	return fmt.Sprintf("config{http_addr=%q log_level=%s database_url_set=%t migrate_database_url_set=%t "+
		"public_base_url_set=%t cookie_key_set=%t code_hmac_key_set=%t smtp_addr_set=%t "+
		"smtp_auth_set=%t smtp_from_set=%t smtp_allow_plaintext=%t trusted_proxy_set=%t "+
		"google_set=%t oidc_issuer_changed=%t}",
		c.HTTPAddr, c.LogLevel, c.DatabaseURL != "", c.MigrateDatabaseURL != "",
		c.PublicBaseURL != "", c.CookieKey != "", c.CodeHMACKey != "", c.SMTPAddr != "",
		c.SMTPPassword != "", c.SMTPFrom != "", c.AllowPlaintextMail(), c.TrustedProxyCIDR != "",
		c.GoogleEnabled(), c.OIDCIssuer != GoogleIssuer)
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
		slog.Bool("smtp_addr_set", c.SMTPAddr != ""),
		slog.Bool("smtp_auth_set", c.SMTPPassword != ""),
		slog.Bool("smtp_from_set", c.SMTPFrom != ""),
		slog.Bool("smtp_allow_plaintext", c.AllowPlaintextMail()),
		slog.Bool("trusted_proxy_set", c.TrustedProxyCIDR != ""),
		slog.Bool("google_set", c.GoogleEnabled()),
		slog.Bool("oidc_issuer_changed", c.OIDCIssuer != GoogleIssuer),
	)
}
