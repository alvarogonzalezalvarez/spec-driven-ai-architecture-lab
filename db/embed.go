// Package db embeds the goose migrations into the binary, so `app migrate`
// needs no files at runtime (distroless image, no shell).
package db

import "embed"

// Migrations holds db/migrations/*.sql under the "migrations" directory.
//
//go:embed migrations/*.sql
var Migrations embed.FS
