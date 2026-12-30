// Command app is the single binary of the product:
//
//	app serve        run the HTTP server (default)
//	app migrate ...  run the embedded goose migrations
//	app healthcheck  call HealthService.Check on the local server
//	app admin ...    operator commands on families, as the database owner
//	app user ...     operator commands on users, as the database owner
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/config"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/family"
	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/health"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/healthcheck"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/mail"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/migrate"
	platformdb "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/platform/db"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/server"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/web"
)

const usage = "usage: app [serve | migrate up|down|status | healthcheck | admin bootstrap --family <name> | user ...]"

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
	// After the first signal, restore the default handling: a second SIGINT or
	// SIGTERM terminates the process instead of waiting for the drain.
	context.AfterFunc(ctx, stop)

	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "serve":
		return runServe(ctx, cfg, logger, stderr)
	case "migrate":
		return runMigrate(ctx, cfg, args, logger, stdout, stderr)
	case "admin":
		return runAdmin(ctx, cfg, args, logger, stdout, stderr)
	case "user":
		return runUser(ctx, cfg, args, logger, stdout, stderr)
	case "healthcheck":
		return runHealthcheck(ctx, cfg, stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "error: unknown command %q\n%s\n", cmd, usage)
		return 2
	}
}

func runServe(ctx context.Context, cfg config.Config, logger *slog.Logger, stderr io.Writer) int {
	if err := cfg.RequireServe(); err != nil {
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 1
	}

	pool, err := platformdb.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	defer pool.Close()

	sender, err := mail.NewSender(mail.Config{
		Addr: cfg.SMTPAddr, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword,
		From: cfg.SMTPFrom, AllowPlaintext: cfg.AllowPlaintextMail(),
	}, logger, time.Now)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	// The mail in flight shares the time that the requests get to finish, so
	// that a relay that hangs does not stretch the shutdown (spec 02, AC-26).
	mailCtx, abandonMail := context.WithCancel(context.Background())
	defer abandonMail()
	stopMailTimer := context.AfterFunc(ctx, func() {
		time.AfterFunc(server.ShutdownTimeout-time.Second, abandonMail)
	})
	defer stopMailTimer()
	defer sender.Close(mailCtx)

	queries := sqlcgen.New(pool)
	pinger := health.PingerFunc(func(ctx context.Context) error {
		_, err := queries.Ping(ctx)
		return err
	})
	sealer, err := auth.NewSealer(cfg.CookieKeyBytes(), time.Now)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	sessions := auth.NewSessions(pool, logger, time.Now)
	invites := auth.NewInvites(pool, sealer, logger, time.Now)
	var google *auth.Google
	if cfg.GoogleEnabled() {
		google = auth.NewGoogle(auth.GoogleConfig{
			ClientID: cfg.GoogleClientID, ClientSecret: cfg.GoogleClientSecret, Issuer: cfg.OIDCIssuer,
			RedirectURL: cfg.PublicBaseURL + auth.GoogleCallbackPath,
		}, sealer, time.Now)
	}
	signIn := auth.NewSignIn(cfg.PublicBaseURL, pool, sealer, cfg.CodeHMACKeyBytes(), sender, google, sessions, invites, logger, time.Now)
	handler := server.NewHandler(server.Deps{
		Health:   health.NewService(pinger, logger),
		Auth:     auth.NewService(sessions, signIn, logger),
		Family:   family.NewService(pool, sessions, invites, cfg.PublicBaseURL, logger),
		Sessions: sessions,
		Invites:  invites,
		Google:   signIn,
		Logger:   logger,
		Static:   web.Dist(),

		TrustedProxy: cfg.TrustedProxy(),
	})

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.HTTPAddr)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "error: cannot listen on HTTP_ADDR")
		return 1
	}
	logger.Info("listening", "addr", ln.Addr().String())

	if err := server.Serve(ctx, ln, handler, logger); err != nil {
		logger.Error("server stopped", "error", err)
		return 1
	}
	return 0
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

func runHealthcheck(ctx context.Context, cfg config.Config, stdout, stderr io.Writer) int {
	url, err := healthcheck.LocalURL(cfg.HTTPAddr)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if err := healthcheck.Check(ctx, url, nil); err != nil {
		_, _ = fmt.Fprintln(stderr, "unhealthy:", err)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, "healthy")
	return 0
}
