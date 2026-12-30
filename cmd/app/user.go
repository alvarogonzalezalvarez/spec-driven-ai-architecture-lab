package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/config"
)

const userUsage = `usage: app user list
       app user disable|enable|delete --user <id>
       app user recover --user <id> --remove google|email|all --email <address>
       app user sessions end --user <id>|--all`

// userCommand is a parsed `app user` command line.
type userCommand struct {
	// name is list, disable, enable, delete, sessions end or recover.
	name string
	// user is unset for list and for sessions end --all.
	user pgtype.UUID
	// remove and email are those of recover.
	remove, email string
}

// runUser runs the operator commands on users, as giftlist_owner.
func runUser(
	ctx context.Context, cfg config.Config, args []string, logger *slog.Logger, stdout, stderr io.Writer,
) int {
	command, ok := parseUserCommand(args)
	if !ok {
		_, _ = fmt.Fprintln(stderr, userUsage)
		return 2
	}
	if err := cfg.RequireMigrate(); err != nil {
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if err := execUser(ctx, cfg.MigrateDatabaseURL, command, logger, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

// execUser runs command and logs its security event, also when it is refused or
// fails. The event names users by ID only.
func execUser(ctx context.Context, dsn string, c userCommand, logger *slog.Logger, stdout io.Writer) error {
	event := []any{"command", "user " + c.name}
	if c.user.Valid {
		event = append(event, "user_id", c.user.String())
	}
	// What a failed command logs: it changed nothing, so no counts.
	asked := len(event)
	var ended auth.Ended
	var err error
	switch c.name {
	case "list":
		var users []auth.UserMembership
		if users, err = auth.ListUsers(ctx, dsn); err == nil {
			printUsers(stdout, users)
		}
	case "disable":
		ended, err = auth.DisableUser(ctx, dsn, c.user, time.Now())
		event = append(event, "ended_sessions", ended.Sessions, "revoked_invitations", ended.Invitations)
	case "enable":
		err = auth.EnableUser(ctx, dsn, c.user)
	case "delete":
		ended, err = auth.DeleteUser(ctx, dsn, c.user, time.Now())
		event = append(event, "ended_sessions", ended.Sessions, "revoked_invitations", ended.Invitations)
	case "recover":
		ended, err = auth.RecoverUser(ctx, dsn, c.user, c.remove, c.email, time.Now())
		// The address is personal data: it is not logged.
		event = append(event, "removed", c.remove,
			"ended_sessions", ended.Sessions, "revoked_invitations", ended.Invitations)
	case "sessions end":
		var count int64
		if c.user.Valid {
			count, err = auth.EndSessions(ctx, dsn, c.user)
		} else {
			count, err = auth.EndAllSessions(ctx, dsn)
			event = append(event, "all_users", true)
		}
		event = append(event, "ended_sessions", count)
	default:
		err = errors.New("unknown command")
	}
	if err != nil {
		// The messages are fixed ones, with no address or connection setting.
		logger.WarnContext(ctx, "operator command", append(event[:asked], "failed", err.Error())...)
		return err
	}
	logger.InfoContext(ctx, "operator command", event...)
	return nil
}

// printUsers writes one tab-separated line per membership. Family and display
// names hold no control characters, so a name cannot break a line.
func printUsers(w io.Writer, users []auth.UserMembership) {
	for _, u := range users {
		state := "enabled"
		if u.Disabled {
			state = "disabled"
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", u.UserID.String(), state,
			cmp.Or(u.Family, "-"), cmp.Or(u.Role, "-"), cmp.Or(u.DisplayName, "-"))
	}
}

// parseUserCommand parses what follows `app user`.
func parseUserCommand(args []string) (userCommand, bool) {
	var none userCommand
	if len(args) == 0 {
		return none, false
	}
	c := userCommand{name: args[0]}
	args = args[1:]
	switch c.name {
	case "list":
		return c, len(args) == 0
	case "disable", "enable", "delete", "recover":
	case "sessions":
		if len(args) == 0 || args[0] != "end" {
			return none, false
		}
		c.name, args = "sessions end", args[1:]
	default:
		return none, false
	}

	flags := flag.NewFlagSet(c.name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	user := flags.String("user", "", "")
	var all *bool
	switch c.name {
	case "sessions end":
		all = flags.Bool("all", false, "")
	case "recover":
		flags.StringVar(&c.remove, "remove", "", "")
		flags.StringVar(&c.email, "email", "", "")
	}
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return none, false
	}
	if all != nil && *all {
		return c, *user == ""
	}
	if err := c.user.Scan(*user); err != nil {
		return none, false
	}
	if c.name == "recover" {
		switch c.remove {
		case auth.RemoveGoogle, auth.RemoveEmail, auth.RemoveAll:
		default:
			return none, false
		}
		return c, c.email != ""
	}
	return c, true
}
