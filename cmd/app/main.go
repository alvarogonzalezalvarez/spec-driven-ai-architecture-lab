// Command app is the single binary of the product: `app migrate` today;
// `serve` and `healthcheck` arrive in the next commit of slice A.
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/config"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/migrate"
)

const usage = "usage: app migrate up|down|status"

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

// run is main without the process globals, so it can be tested.
func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	cfg, err := config.Load(getenv)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	logger := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	switch args[0] {
	case "migrate":
		return runMigrate(ctx, cfg, args[1:], logger, stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "error: unknown command %q\n%s\n", args[0], usage)
		return 2
	}
}

func runMigrate(ctx context.Context, cfg config.Config, args []string, logger *slog.Logger, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	if err := cfg.RequireMigrate(); err != nil {
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	logger.Debug("migrate", "action", args[0], "config", cfg)
	if err := migrate.Run(ctx, cfg.MigrateDatabaseURL, args[0], stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}
