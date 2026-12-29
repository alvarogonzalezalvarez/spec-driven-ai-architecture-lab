// Package repocheck tests facts about the repository itself that no compiler or
// linter checks. It holds tests only.
package repocheck

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// root is the repository root as seen from this package's directory.
const root = "../.."

// occurrence is one place where a version is written by hand. The pattern has
// one capture group, the version.
type occurrence struct {
	file    string
	pattern string
}

// TestRepo_VersionsInSync compares the versions that are repeated by hand. The
// first occurrence of each group is the source the others must equal. A pattern
// that no longer matches exactly once fails: a silent miss would pass for good.
//
// In the Dockerfile only the FROM and RUN lines are checked, not the comments.
// Whether a digest holds the version of its tag is checked by the RUN test
// lines when the image is built.
func TestRepo_VersionsInSync(t *testing.T) {
	groups := map[string][]occurrence{
		"node": {
			{"mise.toml", `(?m)^node = "([^"]+)"`},
			{"Dockerfile", `(?m)^FROM node:([0-9.]+)-`},
			{"Dockerfile", `(?m)^RUN test "\$\(node --version\)" = "v([^"]+)"$`},
		},
		"go": {
			{"mise.toml", `(?m)^go = "([^"]+)"`},
			{"Dockerfile", `(?m)^FROM golang:([0-9.]+)-`},
			{"Dockerfile", `(?m)^RUN test "\$\(go env GOVERSION\)" = "go([^"]+)"$`},
		},
		"pnpm": {
			{"mise.toml", `(?m)^pnpm = "([^"]+)"$`},
			// Corepack may append +<hash> to the version.
			{"web/package.json", `"packageManager": "pnpm@([0-9.]+)["+]`},
			{"Dockerfile", `(?m)^RUN npm install .* pnpm@([0-9.]+)$`},
			{"Dockerfile", `(?m)^RUN test "\$\(pnpm --version\)" = "([^"]+)"$`},
		},
		"mock OIDC image": {
			{"compose.yaml", `(?m)^\s*image: (ghcr\.io/navikt/mock-oauth2-server:\S+@sha256:[0-9a-f]{64})`},
			{"internal/server/google_mock_integration_test.go", `(?m)^const mockImage = "(ghcr\.io/navikt/mock-oauth2-server:\S+@sha256:[0-9a-f]{64})"`},
		},
		"postgres image": {
			{"compose.yaml", `(?m)^\s*image: (postgres:\S+@sha256:[0-9a-f]{64})`},
			{"internal/testdb/testdb.go", `(?m)^const Image = "(postgres:\S+@sha256:[0-9a-f]{64})"`},
		},
	}

	for name, occurrences := range groups {
		t.Run(name, func(t *testing.T) {
			source := occurrences[0]
			want := find(t, source)
			for _, o := range occurrences[1:] {
				if got := find(t, o); got != want {
					t.Errorf("%s has %q, but %s has %q", o.file, got, source.file, want)
				}
			}
		})
	}
}

func find(t *testing.T, o occurrence) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, o.file))
	if err != nil {
		t.Fatal(err)
	}
	matches := regexp.MustCompile(o.pattern).FindAllSubmatch(content, -1)
	if len(matches) != 1 {
		t.Fatalf("%s: %q matches %d times, want exactly 1", o.file, o.pattern, len(matches))
	}
	return string(matches[0][1])
}
