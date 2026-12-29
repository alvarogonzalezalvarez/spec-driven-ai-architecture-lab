//go:build integration

package server_test

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	optionsv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/options/v1"
)

// signedIn is a browser of its own with a session opened by an emailed code.
func (f *signInFixture) signedIn(t *testing.T, address string) *browser {
	t.Helper()
	b := f.newClient()
	if got, err := b.verify(t.Context(), b.askCode(t, address)); err != nil || got != authv1.Outcome_OUTCOME_SIGNED_IN {
		t.Fatalf("sign in: %v, %v", got, err)
	}
	return b
}

// googled is a browser with a session opened by Google, which is not fresh.
func (f *signInFixture) googled(t *testing.T) *browser {
	t.Helper()
	b := f.newClient()
	if got := b.google(t, gil); got != "/" {
		t.Fatalf("sent to %q", got)
	}
	return b
}

func (b *browser) startFresh(ctx context.Context) error {
	_, err := send(ctx, b, b.f.client.StartFreshLogin, &authv1.StartFreshLoginRequest{})
	return err
}

// freshCode asks for a fresh-login code and returns the one that was mailed.
func (b *browser) freshCode(t *testing.T) string {
	t.Helper()
	before := len(b.f.mails.sent())
	if err := b.startFresh(t.Context()); err != nil {
		t.Fatalf("StartFreshLogin: %v", err)
	}
	codes := b.f.mails.sent()
	if len(codes) != before+1 {
		t.Fatalf("%d codes mailed, want 1", len(codes)-before)
	}
	return codes[before].Code
}

func (b *browser) verifyFresh(ctx context.Context, code string) error {
	_, err := send(ctx, b, b.f.client.VerifyFreshLogin, &authv1.VerifyFreshLoginRequest{Code: code})
	return err
}

// adminMethod serves a method declared ADMIN, which the app does not have yet,
// behind the interceptor and the sessions of the fixture.
func (f *signInFixture) adminMethod(t *testing.T) func(*browser) error {
	t.Helper()
	options := &descriptorpb.MethodOptions{}
	proto.SetExtension(options, optionsv1.E_Access, optionsv1.Access_ACCESS_ADMIN)
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:        proto.String("test/admin.proto"),
		Package:     proto.String("test"),
		Syntax:      proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{{Name: proto.String("M")}},
		Service: []*descriptorpb.ServiceDescriptorProto{{
			Name: proto.String("S"),
			Method: []*descriptorpb.MethodDescriptorProto{{
				Name: proto.String("Do"), InputType: proto.String(".test.M"), OutputType: proto.String(".test.M"),
				Options: options,
			}},
		}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const procedure = "/test.S/Do"
	ts := httptest.NewServer(connect.NewUnaryHandler(procedure,
		func(context.Context, *connect.Request[emptypb.Empty]) (*connect.Response[emptypb.Empty], error) {
			return connect.NewResponse(&emptypb.Empty{}), nil
		},
		connect.WithSchema(file.Services().Get(0).Methods().Get(0)),
		connect.WithInterceptors(auth.NewInterceptor(f.sessions, slog.New(slog.DiscardHandler), f.clock)),
	))
	t.Cleanup(ts.Close)
	client := connect.NewClient[emptypb.Empty, emptypb.Empty](ts.Client(), ts.URL+procedure)
	return func(b *browser) error {
		_, err := send(t.Context(), b, client.CallUnary, &emptypb.Empty{})
		return err
	}
}

func TestFresh_02AC49_OnlyTheSessionThatVerifiedPasses(t *testing.T) {
	f := newSignInFixture(t)
	f.exec(t, "UPDATE memberships SET role = 'admin'")
	admin := f.adminMethod(t)
	first, second := f.googled(t), f.googled(t)

	for _, b := range []*browser{first, second} {
		if err := admin(b); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("a session opened by Google: %v", err)
		}
	}
	code := first.freshCode(t)
	if sent := f.mails.sent(); sent[len(sent)-1].To != gil.email {
		t.Errorf("the code went to %q", sent[len(sent)-1].To)
	}
	if err := first.verifyFresh(t.Context(), code); err != nil {
		t.Fatalf("VerifyFreshLogin: %v", err)
	}

	if err := admin(first); err != nil {
		t.Errorf("after verifying: %v", err)
	}
	if err := admin(second); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("another session of the user: %v", err)
	}
	f.advance(auth.FreshFor)
	if err := admin(first); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("10 minutes later: %v", err)
	}
}

func TestFresh_02AC50_TheSessionGetsANewIDAndKeepsItsLifetime(t *testing.T) {
	f := newSignInFixture(t)
	b := f.googled(t)
	signedInAt := f.clock()
	old := b.clone()
	f.advance(24 * time.Hour)

	code := b.freshCode(t)
	res, err := send(t.Context(), b, f.client.VerifyFreshLogin, &authv1.VerifyFreshLoginRequest{Code: code})
	if err != nil {
		t.Fatalf("VerifyFreshLogin: %v", err)
	}

	cookie := setCookies(res.Header())[auth.SessionCookie]
	want := int((auth.AbsoluteLifetime - 24*time.Hour).Seconds())
	if cookie == nil || cookie.Value == old.cookies[auth.SessionCookie] || cookie.MaxAge != want {
		t.Errorf("session cookie = %v, want a new ID for %d s", cookie, want)
	}
	if b.cookies[auth.OTPCookie] != "" {
		t.Error("the code cookie stayed")
	}
	if _, err := send(t.Context(), old, f.client.GetViewer, &authv1.GetViewerRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("the old ID: %v", err)
	}
	if got, want := b.viewer(t).GetFreshUntil().AsTime(), f.clock().Add(auth.FreshFor); !got.Equal(want) {
		t.Errorf("fresh until %v, want %v", got, want)
	}
	var created time.Time
	if err := f.owner.QueryRow(t.Context(), "SELECT created_at FROM sessions").Scan(&created); err != nil {
		t.Fatal(err)
	}
	if !created.Equal(signedInAt) {
		t.Errorf("created at %v, want %v", created, signedInAt)
	}
}

func TestFresh_02AC50_ACodeForAReplacedAddressIsRefused(t *testing.T) {
	f := newSignInFixture(t)
	b := f.googled(t)
	code := b.freshCode(t)
	f.exec(t, `INSERT INTO verified_addresses (address, user_id)
		SELECT 'new@example.com', user_id FROM verified_addresses WHERE address = 'gil@example.com'`)
	f.exec(t, "UPDATE identities SET verified_email = 'new@example.com' WHERE verified_email = 'gil@example.com'")

	refused(t, "a code to the old address", b.verifyFresh(t.Context(), code))

	if b.viewer(t).GetFreshUntil() != nil {
		t.Error("the session is fresh")
	}
}

func TestFresh_02AC50_AUserWithoutAnAddressGetsNoCode(t *testing.T) {
	f := newSignInFixture(t)
	b := f.googled(t)
	f.exec(t, "UPDATE identities SET verified_email = NULL WHERE verified_email = 'gil@example.com'")

	if err := b.startFresh(t.Context()); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("StartFreshLogin: %v", err)
	}
	if n := len(f.mails.sent()); n != 0 {
		t.Errorf("%d codes mailed", n)
	}
}

const freshSends = "SELECT count(*) FROM code_sends WHERE kind = 'fresh'"

// seedFresh records n fresh-login sends of the user with address, or of nobody
// known, from sessions that are not this one.
func (f *signInFixture) seedFresh(t *testing.T, n int, address string) {
	t.Helper()
	f.exec(t, `INSERT INTO code_sends (kind, address, client, user_id, session_id, sent_at)
		SELECT 'fresh', $2, '', coalesce((SELECT user_id FROM verified_addresses WHERE address = $2), uuidv7()),
			uuidv7(), $3
		FROM generate_series(1, $1)`, n, address, f.clock().Add(-time.Hour))
}

func TestFresh_02AC51_ASessionGetsFiveCodesADay(t *testing.T) {
	f := newSignInFixture(t)
	b := f.googled(t)
	clones := make([]*browser, 8)
	for i := range clones {
		clones[i] = b.clone()
	}

	var wg sync.WaitGroup
	for _, c := range clones {
		wg.Go(func() {
			if err := c.startFresh(t.Context()); err != nil {
				t.Errorf("StartFreshLogin: %v", err)
			}
		})
	}
	wg.Wait()

	if n := len(f.mails.sent()); n != 5 {
		t.Errorf("%d codes mailed, want 5", n)
	}
	if !strings.Contains(f.logs.String(), `"budget":"fresh","limit":"per session, day"`) {
		t.Errorf("no limit event: %s", f.logs)
	}
}

func TestFresh_02AC51_TheUserAndGlobalLimits(t *testing.T) {
	f := newSignInFixture(t)
	b := f.googled(t)
	f.seedFresh(t, 19, gil.email)

	code := b.freshCode(t)
	before := len(f.mails.sent())
	if err := b.startFresh(t.Context()); err != nil {
		t.Fatalf("over the limit: %v", err)
	}
	if n := len(f.mails.sent()); n != before {
		t.Error("a user got a 21st code")
	}
	// The code that was sent stays usable.
	if err := b.verifyFresh(t.Context(), code); err != nil {
		t.Errorf("the last code sent: %v", err)
	}

	f.exec(t, "DELETE FROM code_sends")
	f.seedFresh(t, 50, "other@example.com")
	if err := b.startFresh(t.Context()); err != nil {
		t.Fatalf("over the global limit: %v", err)
	}
	if n := len(f.mails.sent()); n != before {
		t.Error("a 51st code was sent")
	}
}

func TestFresh_02AC51_TheWindowRolls(t *testing.T) {
	f := newSignInFixture(t)
	b := f.googled(t)
	// Every limit is full, with sends of an hour ago.
	f.seedFresh(t, 50, gil.email)
	f.exec(t, "UPDATE code_sends SET session_id = (SELECT id FROM sessions)")
	if err := b.startFresh(t.Context()); err != nil {
		t.Fatalf("over the limits: %v", err)
	}
	if n := len(f.mails.sent()); n != 0 {
		t.Fatalf("%d codes mailed over the limits", n)
	}

	f.advance(24 * time.Hour)

	b.freshCode(t)
}

func TestFresh_02AC51_TheBudgetsAreApart(t *testing.T) {
	f := newSignInFixture(t)
	f.seed(t, 100, "other@example.com", "203.0.113.9", time.Hour)

	if err := f.browser().startFresh(t.Context()); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("without a session: %v", err)
	}
	if n := f.count(t, freshSends); n != 0 {
		t.Errorf("%d fresh sends without a session", n)
	}
	// The sign-in budget is spent, and a session still gets its code.
	f.googled(t).freshCode(t)
}

func TestFresh_02AC52_ACodeServesOnlyItsPurposeAndSession(t *testing.T) {
	f := newSignInFixture(t)
	first, second := f.signedIn(t, "ann@example.com"), f.signedIn(t, "ann@example.com")
	code := first.freshCode(t)

	stolen := second.clone()
	stolen.cookies[auth.OTPCookie] = first.cookies[auth.OTPCookie]
	refused(t, "in another session", stolen.verifyFresh(t.Context(), code))
	_, err := first.clone().verify(t.Context(), code)
	refused(t, "as a sign-in code", err)
	signIn := second.askCode(t, "ann@example.com")
	refused(t, "a sign-in code as a fresh one", second.verifyFresh(t.Context(), signIn))

	if err := first.verifyFresh(t.Context(), code); err != nil {
		t.Errorf("in its own session: %v", err)
	}
}

func TestFresh_02AC67_OnlyTheAskingSessionSeesTheCodeThatWaits(t *testing.T) {
	f := newSignInFixture(t)
	b, other := f.signedIn(t, "ann@example.com"), f.signedIn(t, "ann@example.com")
	code := b.freshCode(t)

	v := b.viewer(t)
	if v.GetPendingCodePurpose() != authv1.CodePurpose_CODE_PURPOSE_FRESH_LOGIN ||
		v.GetPendingCodeAddress() != "ann@example.com" {
		t.Errorf("viewer = %v", v)
	}
	if got := b.options(t).GetCodeAddress(); got != "" {
		t.Errorf("the sign-in options give %q", got)
	}
	stolen := other.clone()
	stolen.cookies[auth.OTPCookie] = b.cookies[auth.OTPCookie]
	if v := stolen.viewer(t); v.GetPendingCodeAddress() != "" || v.GetPendingCodePurpose() != 0 {
		t.Errorf("another session sees %v", v)
	}
	if err := b.verifyFresh(t.Context(), code); err != nil {
		t.Fatalf("VerifyFreshLogin: %v", err)
	}
	if got := b.viewer(t).GetPendingCodeAddress(); got != "" {
		t.Errorf("after verifying: %q", got)
	}
}

// endSessionsDuring ends the sessions that where selects while call runs: after
// it was authenticated, which gate holds it behind, and before it holds its
// session. It returns what call answered.
func (f *signInFixture) endSessionsDuring(t *testing.T, gate, where string, call func() error) error {
	t.Helper()
	ending, err := pgx.ConnectConfig(t.Context(), f.owner.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ending.Close(context.Background()) })
	exec := func(tx pgx.Tx, sql string) {
		t.Helper()
		if _, err := tx.Exec(t.Context(), sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	// Until someone waits for a lock of another kind than except.
	waiting := func(except string) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			var n int
			if err := f.owner.QueryRow(t.Context(),
				"SELECT count(*) FROM pg_locks WHERE NOT granted AND locktype <> $1", except).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n > 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("the request never waited")
			}
		}
	}

	held, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	exec(held, gate)
	done := make(chan error, 1)
	go func() { done <- call() }()
	waiting("")
	end, err := ending.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	exec(end, "SELECT 1 FROM sessions WHERE "+where+" FOR UPDATE")
	if err := held.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	waiting("advisory")
	// Its codes go with it: a request that held one would deadlock here.
	exec(end, "DELETE FROM sessions WHERE "+where)
	if err := end.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	return <-done
}

func TestFresh_02AC50_ASessionThatEndsMeanwhileDoesNotDeadlock(t *testing.T) {
	for name, tc := range map[string]struct {
		gate string
		call func(context.Context, *browser, string) error
	}{
		"asking again": {
			"SELECT pg_advisory_xact_lock(1, 1)",
			func(ctx context.Context, b *browser, _ string) error { return b.startFresh(ctx) },
		},
		"verifying": {
			"SELECT pg_advisory_xact_lock(hashtextextended(user_id::text, 0)) FROM sessions",
			func(ctx context.Context, b *browser, code string) error { return b.verifyFresh(ctx, code) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			b := f.googled(t)
			code := b.freshCode(t)

			err := f.endSessionsDuring(t, tc.gate, "true", func() error { return tc.call(t.Context(), b, code) })

			if connect.CodeOf(err) != connect.CodeUnauthenticated {
				t.Errorf("err = %v, want Unauthenticated", err)
			}
			if n := f.count(t, "SELECT count(*) FROM login_codes"); n != 0 {
				t.Errorf("%d codes left", n)
			}
		})
	}
}
