package config_test

import (
	"encoding/base64"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/config"
)

// testKey is a valid key that is not one of the development ones.
var testKey = base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))

func serveVars(overrides map[string]string) map[string]string {
	vars := map[string]string{
		"DATABASE_URL":    "postgres://giftlist_app@db:5432/giftlist",
		"PUBLIC_BASE_URL": "https://gifts.example.com",
		"COOKIE_KEY":      testKey,
		"CODE_HMAC_KEY":   testKey,
		"SMTP_ADDR":       "smtp.example.com:587",
		"SMTP_FROM":       "Giftlist <no-reply@example.com>",
	}
	for k, v := range overrides {
		vars[k] = v
	}
	return vars
}

func requireServe(t *testing.T, vars map[string]string) error {
	t.Helper()
	cfg, err := config.Load(env(vars))
	if err != nil {
		t.Fatal(err)
	}
	return cfg.RequireServe()
}

// composeKeys reads the default keys of compose.yaml, so that the refusal
// cannot drift from them.
func composeKeys(t *testing.T) map[string]string {
	t.Helper()
	compose, err := os.ReadFile("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{}
	for _, name := range []string{"COOKIE_KEY", "CODE_HMAC_KEY"} {
		m := regexp.MustCompile(name + `: \$\{` + name + `:-([^}]+)\}`).FindSubmatch(compose)
		if m == nil {
			t.Fatalf("compose.yaml has no default for %s", name)
		}
		keys[name] = string(m[1])
	}
	return keys
}

func TestConfig_02AC12_ValidServeConfiguration(t *testing.T) {
	for _, origin := range []string{
		"https://gifts.example.com", "https://gifts.example.com/", "https://gifts.example.com:8443",
		"http://localhost:8080", "http://127.0.0.1:8080", "http://[::1]:8080",
	} {
		if err := requireServe(t, serveVars(map[string]string{"PUBLIC_BASE_URL": origin})); err != nil {
			t.Errorf("%s: %v", origin, err)
		}
	}
}

func TestConfig_02AC12_MissingMalformedOrShortValuesAreNamedNotEchoed(t *testing.T) {
	short := base64.StdEncoding.EncodeToString([]byte("s3cr3t-too-short"))
	long := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("s3cr3t-x", 5)))
	cases := map[string][]string{
		"PUBLIC_BASE_URL": {
			"", "s3cr3t", "gifts.s3cr3t.com", "http://gifts.s3cr3t.com", "ftp://localhost/s3cr3t",
			"https://s3cr3t@gifts.example.com", "https://gifts.example.com/s3cr3t",
			"https://gifts.example.com?s3cr3t", "https://gifts.example.com#s3cr3t",
			"https://:443", "https://s3cr3t host", "http://localhost.s3cr3t.com",
			"https://gifts.s3cr3t.com:", "http://localhost:", "https://gifts.s3cr3t.com:0",
			"https://gifts.s3cr3t.com:65536", "http://127.0.0.1:99999",
		},
		"COOKIE_KEY":    {"", "s3cr3t not base64", short, long},
		"CODE_HMAC_KEY": {"", "s3cr3t not base64", short, long},
	}
	for name, values := range cases {
		for _, value := range values {
			err := requireServe(t, serveVars(map[string]string{name: value}))
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%s=%q: err = %v, want an error naming the variable", name, value, err)
				continue
			}
			if value != "" && (strings.Contains(err.Error(), value) || strings.Contains(err.Error(), "s3cr3t")) {
				t.Errorf("%s: the error echoes the value: %v", name, err)
			}
		}
	}
}

func TestConfig_02AC12_DevelopmentKeysAreOnlyForLoopback(t *testing.T) {
	for name, key := range composeKeys(t) {
		for _, variable := range []string{"COOKIE_KEY", "CODE_HMAC_KEY"} {
			err := requireServe(t, serveVars(map[string]string{variable: key}))
			if err == nil || !strings.Contains(err.Error(), variable) || strings.Contains(err.Error(), key) {
				t.Errorf("default %s as %s on a public origin: err = %v, want a refusal naming %s",
					name, variable, err, variable)
			}
			local := serveVars(map[string]string{variable: key, "PUBLIC_BASE_URL": "http://localhost:8080"})
			if err := requireServe(t, local); err != nil {
				t.Errorf("default %s as %s on loopback: %v", name, variable, err)
			}
		}
	}
}

func TestConfig_02AC11_PrintingNeverShowsTheKeys(t *testing.T) {
	cfg, err := config.Load(env(serveVars(nil)))
	if err != nil {
		t.Fatal(err)
	}
	if out := cfg.String() + cfg.LogValue().String(); strings.Contains(out, testKey) {
		t.Errorf("a key was printed: %s", out)
	}
}

func TestConfig_02AC26_PlaintextMailIsOnlyForLoopback(t *testing.T) {
	err := requireServe(t, serveVars(map[string]string{"SMTP_ALLOW_PLAINTEXT": "true"}))
	if err == nil || !strings.Contains(err.Error(), "SMTP_ALLOW_PLAINTEXT") {
		t.Errorf("plaintext on a public origin: err = %v, want a refusal naming SMTP_ALLOW_PLAINTEXT", err)
	}
	for name, overrides := range map[string]map[string]string{
		"plaintext on loopback":       {"SMTP_ALLOW_PLAINTEXT": "true", "PUBLIC_BASE_URL": "http://localhost:8080"},
		"STARTTLS on a public origin": {"SMTP_ALLOW_PLAINTEXT": "false"},
	} {
		if err := requireServe(t, serveVars(overrides)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestConfig_02AC26_MailSettingsAreNamedNotEchoed(t *testing.T) {
	for name, tc := range map[string]struct {
		variable string
		vars     map[string]string
	}{
		"no address":       {"SMTP_ADDR", map[string]string{"SMTP_ADDR": ""}},
		"no port":          {"SMTP_ADDR", map[string]string{"SMTP_ADDR": "s3cr3t.example.com"}},
		"no host":          {"SMTP_ADDR", map[string]string{"SMTP_ADDR": ":587"}},
		"port too high":    {"SMTP_ADDR", map[string]string{"SMTP_ADDR": "s3cr3t.example.com:65536"}},
		"no sender":        {"SMTP_FROM", map[string]string{"SMTP_FROM": ""}},
		"not an address":   {"SMTP_FROM", map[string]string{"SMTP_FROM": "s3cr3t"}},
		"two addresses":    {"SMTP_FROM", map[string]string{"SMTP_FROM": "a@example.com, s3cr3t@example.com"}},
		"user alone":       {"SMTP_PASSWORD", map[string]string{"SMTP_USERNAME": "s3cr3t"}},
		"password alone":   {"SMTP_USERNAME", map[string]string{"SMTP_PASSWORD": "s3cr3t"}},
		"not a boolean":    {"SMTP_ALLOW_PLAINTEXT", map[string]string{"SMTP_ALLOW_PLAINTEXT": "s3cr3t"}},
		"not a CIDR":       {"TRUSTED_PROXY_CIDR", map[string]string{"TRUSTED_PROXY_CIDR": "s3cr3t"}},
		"an IP, no prefix": {"TRUSTED_PROXY_CIDR", map[string]string{"TRUSTED_PROXY_CIDR": "10.0.0.1"}},
		"mapped, too wide": {"TRUSTED_PROXY_CIDR", map[string]string{"TRUSTED_PROXY_CIDR": "::ffff:172.20.0.0/80"}},
	} {
		err := requireServe(t, serveVars(tc.vars))
		if err == nil || !strings.Contains(err.Error(), tc.variable) {
			t.Errorf("%s: err = %v, want an error naming %s", name, err, tc.variable)
			continue
		}
		if strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("%s: the error echoes the value: %v", name, err)
		}
	}
}

func TestConfig_02AC21_TheTrustedProxyIsOptional(t *testing.T) {
	for value, want := range map[string]string{
		"": "invalid Prefix", "172.20.0.0/16": "172.20.0.0/16", "172.20.3.4/16": "172.20.0.0/16",
		"fd00::/8": "fd00::/8", "::ffff:172.20.3.4/112": "172.20.0.0/16",
	} {
		vars := serveVars(map[string]string{"TRUSTED_PROXY_CIDR": value})
		cfg, err := config.Load(env(vars))
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.RequireServe(); err != nil {
			t.Errorf("%q: %v", value, err)
		}
		if got := cfg.TrustedProxy().String(); got != want {
			t.Errorf("%q: trusted proxy = %s, want %s", value, got, want)
		}
	}
}

func TestConfig_02AC26_PrintingNeverShowsTheMailSettings(t *testing.T) {
	cfg, err := config.Load(env(serveVars(map[string]string{
		"SMTP_ADDR": "s3cr3t.example.com:587", "SMTP_USERNAME": "s3cr3t-user",
		"SMTP_PASSWORD": "s3cr3t-password", "SMTP_FROM": "s3cr3t@example.com",
	})))
	if err != nil {
		t.Fatal(err)
	}
	if out := cfg.String() + cfg.LogValue().String(); strings.Contains(out, "s3cr3t") {
		t.Errorf("a mail setting was printed: %s", out)
	}
}

func TestConfig_02AC31_AnotherIssuerIsOnlyForLoopback(t *testing.T) {
	const mock = "http://mock-oauth2:8080/default"
	err := requireServe(t, serveVars(map[string]string{"OIDC_ISSUER": mock}))
	if err == nil || !strings.Contains(err.Error(), "OIDC_ISSUER") || strings.Contains(err.Error(), "mock-oauth2") {
		t.Errorf("another issuer on a public origin: err = %v, want a refusal naming OIDC_ISSUER", err)
	}
	local := map[string]string{"OIDC_ISSUER": mock, "PUBLIC_BASE_URL": "http://localhost:8080"}
	if err := requireServe(t, serveVars(local)); err != nil {
		t.Errorf("another issuer on loopback: %v", err)
	}
	for _, issuer := range []string{"", "https://accounts.google.com"} {
		if err := requireServe(t, serveVars(map[string]string{"OIDC_ISSUER": issuer})); err != nil {
			t.Errorf("%q on a public origin: %v", issuer, err)
		}
	}
}

func TestConfig_GoogleSettingsAreNamedNotEchoed(t *testing.T) {
	const local = "http://localhost:8080"
	for name, tc := range map[string]struct {
		variable string
		vars     map[string]string
	}{
		"secret alone":    {"GOOGLE_CLIENT_ID", map[string]string{"GOOGLE_CLIENT_SECRET": "s3cr3t"}},
		"ID alone":        {"GOOGLE_CLIENT_SECRET", map[string]string{"GOOGLE_CLIENT_ID": "s3cr3t"}},
		"no scheme":       {"OIDC_ISSUER", map[string]string{"OIDC_ISSUER": "s3cr3t", "PUBLIC_BASE_URL": local}},
		"another scheme":  {"OIDC_ISSUER", map[string]string{"OIDC_ISSUER": "ftp://s3cr3t", "PUBLIC_BASE_URL": local}},
		"no host":         {"OIDC_ISSUER", map[string]string{"OIDC_ISSUER": "https:///s3cr3t", "PUBLIC_BASE_URL": local}},
		"user in the URL": {"OIDC_ISSUER", map[string]string{"OIDC_ISSUER": "http://s3cr3t@idp", "PUBLIC_BASE_URL": local}},
		"a query":         {"OIDC_ISSUER", map[string]string{"OIDC_ISSUER": "http://idp?s3cr3t", "PUBLIC_BASE_URL": local}},
		"a fragment":      {"OIDC_ISSUER", map[string]string{"OIDC_ISSUER": "http://idp#s3cr3t", "PUBLIC_BASE_URL": local}},
		"an empty port":   {"OIDC_ISSUER", map[string]string{"OIDC_ISSUER": "http://s3cr3t:", "PUBLIC_BASE_URL": local}},
		"port too high":   {"OIDC_ISSUER", map[string]string{"OIDC_ISSUER": "http://s3cr3t:99999", "PUBLIC_BASE_URL": local}},
	} {
		err := requireServe(t, serveVars(tc.vars))
		if err == nil || !strings.Contains(err.Error(), tc.variable) {
			t.Errorf("%s: err = %v, want an error naming %s", name, err, tc.variable)
			continue
		}
		if strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("%s: the error echoes the value: %v", name, err)
		}
	}
}

func TestConfig_GoogleIsOffWithoutItsSettingsAndTheyAreNeverPrinted(t *testing.T) {
	off, err := config.Load(env(serveVars(nil)))
	if err != nil {
		t.Fatal(err)
	}
	on, err := config.Load(env(serveVars(map[string]string{
		"GOOGLE_CLIENT_ID": "s3cr3t-id", "GOOGLE_CLIENT_SECRET": "s3cr3t-secret",
	})))
	if err != nil {
		t.Fatal(err)
	}
	if off.GoogleEnabled() || !on.GoogleEnabled() || off.OIDCIssuer != config.GoogleIssuer {
		t.Errorf("enabled = %t and %t, default issuer = %q", off.GoogleEnabled(), on.GoogleEnabled(), off.OIDCIssuer)
	}
	if out := on.String() + on.LogValue().String(); strings.Contains(out, "s3cr3t") {
		t.Errorf("a Google setting was printed: %s", out)
	}
}
