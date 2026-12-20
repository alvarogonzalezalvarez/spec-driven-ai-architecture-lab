// Package db opens the PostgreSQL connection pool of the runtime role.
package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
)

// maxConns is small on purpose: the app shares a NAS with other workloads
// (AGENTS.md, Environment).
const maxConns = 5

// NewPool creates a pool for dsn. It does not connect: pgxpool dials lazily, so
// the server starts, and Check reports NOT_SERVING, while the database is down.
//
// Errors are fixed messages: the driver's text can carry the DSN.
func NewPool(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("DATABASE_URL is not a valid connection string")
	}
	cfg.MaxConns = maxConns

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("cannot create the database pool")
	}
	return pool, nil
}
