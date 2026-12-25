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
