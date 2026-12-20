// Package migrate runs the goose migrations embedded in the binary.
package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	// Registers the "pgx" database/sql driver.
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/db"
)

// connectTimeout bounds the first connection to the database, so an
// unreachable host fails visibly instead of waiting for the OS TCP timeout.
const connectTimeout = 30 * time.Second

// Run executes action ("up", "down" or "status") against the database at dsn,
// writing a short report to out. "down" reverts one migration.
//
// Connection errors are replaced by a fixed message: the driver's text can
// carry the host or user, and DSN details are never printed (spec 01).
func Run(ctx context.Context, dsn, action string, out io.Writer) error {
	switch action {
	case "up", "down", "status":
	default:
		return fmt.Errorf("unknown migrate action %q: want up, down or status", action)
	}

	conn, err := sql.Open("pgx", dsn)
	if err != nil {
		return errors.New("invalid database connection settings")
	}
	defer func() { _ = conn.Close() }()

	// Bound only the connection attempt, not the migrations themselves.
	pingCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if err := conn.PingContext(pingCtx); err != nil {
		return errors.New("cannot connect to the database (details withheld: they may contain connection settings)")
	}

	sub, err := fs.Sub(db.Migrations, "migrations")
	if err != nil {
		return fmt.Errorf("open embedded migrations: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, sub)
	if err != nil {
		return fmt.Errorf("create migration provider: %w", err)
	}

	switch action {
	case "up":
		return up(ctx, provider, out)
	case "down":
		return down(ctx, provider, out)
	default:
		return status(ctx, provider, out)
	}
}

func up(ctx context.Context, p *goose.Provider, out io.Writer) error {
	results, err := p.Up(ctx)
	if err != nil {
		return fmt.Errorf("migrate up: %w", err)
	}
	if len(results) == 0 {
		_, _ = fmt.Fprintln(out, "database is up to date")
		return nil
	}
	for _, r := range results {
		_, _ = fmt.Fprintf(out, "applied %s\n", r.Source.Path)
	}
	return nil
}

func down(ctx context.Context, p *goose.Provider, out io.Writer) error {
	r, err := p.Down(ctx)
	if errors.Is(err, goose.ErrNoNextVersion) {
		_, _ = fmt.Fprintln(out, "nothing to revert")
		return nil
	}
	if err != nil {
		return fmt.Errorf("migrate down: %w", err)
	}
	_, _ = fmt.Fprintf(out, "reverted %s\n", r.Source.Path)
	return nil
}

func status(ctx context.Context, p *goose.Provider, out io.Writer) error {
	statuses, err := p.Status(ctx)
	if err != nil {
		return fmt.Errorf("migrate status: %w", err)
	}
	for _, s := range statuses {
		_, _ = fmt.Fprintf(out, "%-10s %s\n", s.State, s.Source.Path)
	}
	return nil
}
