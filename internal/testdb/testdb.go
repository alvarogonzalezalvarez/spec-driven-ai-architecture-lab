//go:build integration

// Package testdb starts a throwaway PostgreSQL for the integration tests
// (build tag `integration`, spec 01 test plan).
//
// The database is initialised from db/init/01-roles.sql, the same single file
// that Compose mounts: there is no inline copy of the roles. Every password
// comes from the environment and none is ever stored; `mise run
// test:integration` generates a fresh set for each run.
package testdb

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// Image pins PostgreSQL 18.7 (ADR-002) by tag and by the digest of the
// multi-arch image index, as printed by `docker buildx imagetools inspect
// postgres:18.7` on 2026-12-20. It is the index digest, not the digest of a
// single-platform manifest. Docker resolves by digest; the tag documents the
// intent. Bump both together with ADR-002.
const Image = "postgres:18.7@sha256:5bf055c7e002b432aea71501b03b09c53097f68e4456a87529efb48637fae579"

// Environment variables that carry the passwords. The first two are the ones
// db/init/01-roles.sql reads; the third is the container's superuser.
const (
	envOwner = "GIFTLIST_OWNER_PASSWORD"
	envApp   = "GIFTLIST_APP_PASSWORD"
	envSuper = "GIFTLIST_TEST_SUPERUSER_PASSWORD"
)

const (
	database  = "giftlist"
	superuser = "postgres"
)

// DB is a running, initialised PostgreSQL. Roles and schema exist; migrations
// do not run until a test applies them.
type DB struct {
	endpoint string // host:port as seen from the test process
	owner    string
	app      string
}

// Start runs PostgreSQL in a container and registers its termination with
// t.Cleanup. That explicit terminate is the only cleanup: `mise run
// test:integration` disables the Ryuk reaper (TESTCONTAINERS_RYUK_DISABLED), so
// a hard timeout or a kill -9 can leave the container behind; it carries the
// label org.testcontainers=true. A missing password is a test failure, never a
// skip.
func Start(t *testing.T) *DB {
	t.Helper()
	d := &DB{owner: requireEnv(t, envOwner), app: requireEnv(t, envApp)}
	super := requireEnv(t, envSuper)

	ctr, err := postgres.Run(t.Context(), Image,
		postgres.WithDatabase(database),
		postgres.WithUsername(superuser),
		postgres.WithPassword(super),
		postgres.WithInitScripts(initScript(t)),
		testcontainers.WithEnv(map[string]string{
			envOwner: d.owner,
			envApp:   d.app,
		}),
		postgres.BasicWaitStrategies(),
	)
	// Right after Run and before the error check, as the library asks: it
	// also terminates a container that started but failed its wait strategy.
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start PostgreSQL %s: %v", Image, err)
	}

	d.endpoint, err = ctr.PortEndpoint(t.Context(), "5432/tcp", "")
	if err != nil {
		t.Fatalf("resolve the PostgreSQL endpoint: %v", err)
	}
	return d
}

// OwnerDSN is the DSN of giftlist_owner (MIGRATE_DATABASE_URL).
func (d *DB) OwnerDSN() string { return d.dsn("giftlist_owner", d.owner) }

// AppDSN is the DSN of giftlist_app (DATABASE_URL).
func (d *DB) AppDSN() string { return d.dsn("giftlist_app", d.app) }

// Owner opens a connection as giftlist_owner, closed when the test ends.
func (d *DB) Owner(t *testing.T) *pgx.Conn { t.Helper(); return connect(t, d.OwnerDSN()) }

// App opens a connection as giftlist_app, closed when the test ends.
func (d *DB) App(t *testing.T) *pgx.Conn { t.Helper(); return connect(t, d.AppDSN()) }

func (d *DB) dsn(user, password string) string {
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, password),
		Host:     d.endpoint,
		Path:     "/" + database,
		RawQuery: "sslmode=disable",
	}
	return u.String()
}

func connect(t *testing.T, dsn string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect to the test database: %v", err)
	}
	// t.Context is already cancelled when cleanups run, so close with a fresh one.
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func requireEnv(t *testing.T, name string) string {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		t.Fatalf("%s is not set: run the integration tests with `mise run test:integration`, "+
			"which generates throwaway passwords for each run", name)
	}
	return v
}

// initScript finds db/init/01-roles.sql by walking up from the test's working
// directory (the package directory) to the module root.
func initScript(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			script := filepath.Join(dir, "db", "init", "01-roles.sql")
			if _, err := os.Stat(script); err != nil {
				t.Fatalf("roles script not found: %v", err)
			}
			return script
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test's working directory")
		}
		dir = parent
	}
}
