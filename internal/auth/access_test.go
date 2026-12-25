package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"

	optionsv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/options/v1"
)

// undeclared is a method descriptor with no access option.
func undeclared(t *testing.T) any {
	t.Helper()
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:        proto.String("test/undeclared.proto"),
		Package:     proto.String("test"),
		Syntax:      proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{{Name: proto.String("M")}},
		Service: []*descriptorpb.ServiceDescriptorProto{{
			Name: proto.String("S"),
			Method: []*descriptorpb.MethodDescriptorProto{{
				Name: proto.String("Do"), InputType: proto.String(".test.M"), OutputType: proto.String(".test.M"),
			}},
		}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return file.Services().Get(0).Methods().Get(0)
}

func TestAccess_02AC08_AMethodWithoutAccessIsDenied(t *testing.T) {
	if got := accessOf(undeclared(t)); got != optionsv1.Access_ACCESS_UNSPECIFIED {
		t.Fatalf("access of an undeclared method = %v", got)
	}
	called := false
	i := NewInterceptor(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Now)
	// A request built by hand carries no schema, so no access either.
	_, err := i.WrapUnary(func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
		called = true
		return nil, nil
	})(t.Context(), connect.NewRequest(&descriptorpb.DescriptorProto{}))
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied || called {
		t.Fatalf("err = %v, handler called = %v; want PermissionDenied and no call", err, called)
	}
}

func TestAccess_02AC08_Levels(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	stale := Viewer{Role: "member"}
	fresh := Viewer{Role: "member", FreshAt: now}
	admin := Viewer{Role: "admin"}
	freshAdmin := Viewer{Role: "admin", FreshAt: now}

	for name, tc := range map[string]struct {
		access optionsv1.Access
		viewer Viewer
		want   connect.Code // 0 allows
	}{
		"session":               {optionsv1.Access_ACCESS_SESSION, stale, 0},
		"fresh, stale":          {optionsv1.Access_ACCESS_FRESH, stale, connect.CodeFailedPrecondition},
		"fresh":                 {optionsv1.Access_ACCESS_FRESH, fresh, 0},
		"admin, member":         {optionsv1.Access_ACCESS_ADMIN, fresh, connect.CodePermissionDenied},
		"admin, stale":          {optionsv1.Access_ACCESS_ADMIN, admin, connect.CodeFailedPrecondition},
		"admin":                 {optionsv1.Access_ACCESS_ADMIN, freshAdmin, 0},
		"unspecified":           {optionsv1.Access_ACCESS_UNSPECIFIED, freshAdmin, connect.CodePermissionDenied},
		"a level not yet known": {optionsv1.Access(99), freshAdmin, connect.CodePermissionDenied},
	} {
		err := authorize(tc.access, tc.viewer, now)
		var connectErr *connect.Error
		switch {
		case tc.want == 0 && err != nil:
			t.Errorf("%s: %v, want allowed", name, err)
		case tc.want != 0 && (!errors.As(err, &connectErr) || connectErr.Code() != tc.want):
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
}

func TestAccess_02AC08_StreamsAreDenied(t *testing.T) {
	called := false
	i := NewInterceptor(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Now)
	err := i.WrapStreamingHandler(func(context.Context, connect.StreamingHandlerConn) error {
		called = true
		return nil
	})(t.Context(), nil)
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied || called {
		t.Fatalf("err = %v, handler called = %v; want PermissionDenied and no call", err, called)
	}
}

func TestAccess_02AC11_StoreErrorsAreLoggedWithoutTheirText(t *testing.T) {
	for name, tc := range map[string]struct {
		err          error
		level, cause string
	}{
		"client gone": {fmt.Errorf("host=db.internal: %w", context.Canceled), "DEBUG", "canceled"},
		"timeout":     {fmt.Errorf("host=db.internal: %w", context.DeadlineExceeded), "ERROR", "timeout"},
		"other":       {errors.New("host=db.internal"), "ERROR", "other"},
	} {
		var logs bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		logStoreError(t.Context(), logger, "session lookup", tc.err)

		got := logs.String()
		if !strings.Contains(got, `"level":"`+tc.level+`"`) || !strings.Contains(got, `"cause":"`+tc.cause+`"`) {
			t.Errorf("%s: log = %s, want level %s and cause %s", name, got, tc.level, tc.cause)
		}
		if strings.Contains(got, "db.internal") {
			t.Errorf("%s: the error text was logged: %s", name, got)
		}
	}
}
