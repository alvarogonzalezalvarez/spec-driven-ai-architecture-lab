package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/config"
)

const adminUsage = "usage: app admin bootstrap --family <name>"

// runAdmin runs the operator commands, as giftlist_owner.
func runAdmin(
	ctx context.Context, cfg config.Config, args []string, logger *slog.Logger, stdout, stderr io.Writer,
) int {
	family, ok := bootstrapFamily(args)
	if !ok {
		_, _ = fmt.Fprintln(stderr, adminUsage)
		return 2
	}
	for _, check := range []func() error{cfg.RequireMigrate, cfg.RequirePublicBaseURL} {
		if err := check(); err != nil {
			_, _ = fmt.Fprintln(stderr, "error:", err)
			return 1
		}
	}

	inv, err := auth.Bootstrap(ctx, cfg.MigrateDatabaseURL, family, time.Now())
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	// The security event never carries the token: only stdout gets the link.
	logger.Info("operator command", "command", "admin bootstrap",
		"family_id", inv.FamilyID.String(), "revoked_invitations", inv.Revoked)
	_, _ = fmt.Fprintf(stderr, "Admin invitation, single use, valid until %s:\n",
		inv.Expires.UTC().Format(time.RFC3339))
	_, _ = fmt.Fprintf(stdout, "%s/invite/%s\n", cfg.PublicBaseURL, inv.Token)
	return 0
}

// bootstrapFamily parses `bootstrap --family <name>`.
func bootstrapFamily(args []string) (string, bool) {
	if len(args) == 0 || args[0] != "bootstrap" {
		return "", false
	}
	flags := flag.NewFlagSet("bootstrap", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	family := flags.String("family", "", "")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return "", false
	}
	name := strings.TrimSpace(*family)
	if name == "" || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return "", false
	}
	return name, true
}
