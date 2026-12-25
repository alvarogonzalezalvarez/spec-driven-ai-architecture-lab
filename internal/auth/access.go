package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	optionsv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/options/v1"
)

// The messages a refused request gets. They are fixed: nothing about the
// session or the database reaches the client.
var (
	errDenied        = errors.New("not allowed")
	errSignIn        = errors.New("sign in required")
	errFreshRequired = errors.New("fresh login required")
	errUnavailable   = errors.New("try again later")
)

// Authenticator turns a session token into a viewer scope.
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (Viewer, error)
}

// requestTimeout bounds a method that needs a session, lookup included, so that
// a database that does not answer ends in Unavailable instead of a request that
// waits for the client to give up.
const requestTimeout = 5 * time.Second

type viewerKey struct{}

// ViewerFrom returns the scope that the access interceptor established. It is
// absent in PUBLIC methods.
func ViewerFrom(ctx context.Context) (Viewer, bool) {
	v, ok := ctx.Value(viewerKey{}).(Viewer)
	return v, ok
}

// accessOf reads the access option of a method. A schema that is not a method
// descriptor, or a method without the option, is UNSPECIFIED.
func accessOf(schema any) optionsv1.Access {
	method, ok := schema.(protoreflect.MethodDescriptor)
	if !ok {
		return optionsv1.Access_ACCESS_UNSPECIFIED
	}
	access, _ := proto.GetExtension(method.Options(), optionsv1.E_Access).(optionsv1.Access)
	return access
}

// authorize applies the access level of a method to a valid session (spec 02,
// request guard). Anything it does not know is refused.
func authorize(access optionsv1.Access, v Viewer, now time.Time) error {
	_, fresh := v.FreshUntil(now)
	switch access {
	case optionsv1.Access_ACCESS_SESSION:
		return nil
	case optionsv1.Access_ACCESS_FRESH:
	case optionsv1.Access_ACCESS_ADMIN:
		// The role first: a member is not asked to verify for nothing.
		if v.Role != "admin" {
			return connect.NewError(connect.CodePermissionDenied, errDenied)
		}
	default:
		return connect.NewError(connect.CodePermissionDenied, errDenied)
	}
	if !fresh {
		return connect.NewError(connect.CodeFailedPrecondition, errFreshRequired)
	}
	return nil
}

type interceptor struct {
	sessions Authenticator
	logger   *slog.Logger
	now      func() time.Time
}

// NewInterceptor enforces the access option of every method. It denies a
// method that declares none, and every stream: no RPC streams yet, and the
// first one that does must say how it is authorised.
func NewInterceptor(sessions Authenticator, logger *slog.Logger, now func() time.Time) connect.Interceptor {
	return &interceptor{sessions: sessions, logger: logger, now: now}
}

func (i *interceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		access := accessOf(req.Spec().Schema)
		switch access {
		case optionsv1.Access_ACCESS_PUBLIC:
			return next(ctx, req)
		case optionsv1.Access_ACCESS_UNSPECIFIED:
			return nil, connect.NewError(connect.CodePermissionDenied, errDenied)
		}

		ctx, cancel := context.WithTimeout(ctx, requestTimeout)
		defer cancel()

		cookie, err := (&http.Request{Header: req.Header()}).Cookie(SessionCookie)
		if err != nil {
			return nil, connect.NewError(connect.CodeUnauthenticated, errSignIn)
		}
		if i.sessions == nil {
			return nil, connect.NewError(connect.CodeUnavailable, errUnavailable)
		}
		viewer, err := i.sessions.Authenticate(ctx, cookie.Value)
		if errors.Is(err, ErrNoSession) {
			// The cookie is left alone: a request that carries a token just
			// rotated away must not clear the new one.
			return nil, connect.NewError(connect.CodeUnauthenticated, errSignIn)
		}
		if err != nil {
			logStoreError(ctx, i.logger, "session lookup", err)
			return nil, connect.NewError(connect.CodeUnavailable, errUnavailable)
		}
		if err := authorize(access, viewer, i.now()); err != nil {
			return nil, err
		}
		return next(context.WithValue(ctx, viewerKey{}, viewer), req)
	}
}

func (i *interceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (i *interceptor) WrapStreamingHandler(connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(context.Context, connect.StreamingHandlerConn) error {
		return connect.NewError(connect.CodePermissionDenied, errDenied)
	}
}

// logStoreError records a database failure without its text, which can carry
// the host, the user or the database name. The SQLSTATE and the fixed cause are
// safe. A client that went away is not a failure of the database: any caller
// can cause it, so it is only a debug line.
func logStoreError(ctx context.Context, logger *slog.Logger, operation string, err error) {
	sqlState := ""
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		sqlState = pgErr.Code
	}
	level, cause := slog.LevelError, "other"
	switch {
	case errors.Is(err, context.Canceled):
		level, cause = slog.LevelDebug, "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		cause = "timeout"
	}
	logger.Log(ctx, level, "database operation failed",
		"operation", operation, "cause", cause, "sqlstate", sqlState)
}
