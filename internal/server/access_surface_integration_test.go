//go:build integration

package server_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	optionsv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/options/v1"
)

// routes are the patterns that server.go registers, as written there.
func routes(t *testing.T) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "server.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc" {
			return true
		}
		if pattern, ok := call.Args[0].(*ast.Ident); ok {
			out = append(out, pattern.Name)
		} else {
			t.Errorf("a route that is not a named pattern: %v", call.Args[0])
		}
		return true
	})
	slices.Sort(out)
	return out
}

// Every way in is listed here. A new public method or route fails this test
// until someone decides that it cannot give a session without a proof.
func TestAccess_02AC39_NothingGivesASessionWithoutAProof(t *testing.T) {
	// "route" is a Connect service: its methods are checked below.
	want := []string{"callbackPattern", "invitePattern", "route", "route", "route", "spaPattern"}
	if got := routes(t); !slices.Equal(got, want) {
		t.Errorf("routes = %v, want %v", got, want)
	}

	f := newSignInFixture(t)
	// What each public method answers to a browser with no proof: it got as far
	// as it can.
	answers := map[string]int{
		"AcceptInvitation": http.StatusUnauthorized, "Check": http.StatusOK,
		"CancelPendingStep": http.StatusOK, "GetSignInOptions": http.StatusOK,
		"RejectInvitation": http.StatusOK,
		"StartEmailCode":   http.StatusOK, "StartGoogleLogin": http.StatusOK,
		"VerifyEmailCode": http.StatusBadRequest,
	}
	var public []string
	for _, m := range methods(t) {
		name := string(m.Parent().FullName()) + "/" + string(m.Name())
		isPublic := access(m) == optionsv1.Access_ACCESS_PUBLIC
		if isPublic {
			public = append(public, string(m.Name()))
		}
		// An invitation is no proof: the browser holds one.
		b := f.invited(t)
		// A request with the fields that the method takes, none of them a proof.
		body := "{}"
		switch m.Name() {
		case "StartEmailCode":
			body = `{"address":"ann@example.com"}`
		case "AcceptInvitation":
			body = `{"displayName":"X"}`
		case "VerifyEmailCode":
			// Against a code of this browser, so that it is compared.
			body = `{"code":"` + wrong(b.askCode(t, "ann@example.com")) + `"}`
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.url+"/"+name, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		for cookie, value := range b.cookies {
			req.AddCookie(&http.Cookie{Name: cookie, Value: value, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
		}
		res, err := noRedirect.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if c := setCookies(res.Header)[auth.SessionCookie]; c != nil && c.Value != "" {
			t.Errorf("%s gave a session", name)
		}
		want, known := answers[string(m.Name())]
		if !isPublic {
			want, known = http.StatusUnauthorized, true
		}
		if known && res.StatusCode != want {
			t.Errorf("%s = %d, want %d", name, res.StatusCode, want)
		}
	}
	slices.Sort(public)
	wantPublic := slices.Sorted(maps.Keys(answers))
	if !slices.Equal(public, wantPublic) {
		t.Errorf("public methods = %v, want %v", public, wantPublic)
	}

	for _, path := range []string{
		"/", "/sign-in?outcome=signed_in", "/invite/" + inviteLink,
		auth.GoogleCallbackPath, auth.GoogleCallbackPath + "?code=x&state=y",
	} {
		if c := setCookies(getPage(t, f.url+path).header)[auth.SessionCookie]; c != nil && c.Value != "" {
			t.Errorf("%s gave a session", path)
		}
	}
	if n := f.count(t, sessionCount); n != 0 {
		t.Errorf("%d sessions", n)
	}
}

// Both pathways ask for an invitation and open the same kind of session.
func TestAccess_02AC39_BothPathwaysFollowTheSameRules(t *testing.T) {
	f := newSignInFixture(t)

	stranger := f.browser()
	if got := stranger.google(t, newcomer); got != outcomePage("needs_invitation") {
		t.Errorf("Google without an invitation: %q", got)
	}
	if stranger.sends(t, "stranger@example.com") {
		t.Error("a code was sent without an invitation")
	}

	session := map[string]string{}
	var signedIn []*browser
	for name, prove := range map[string]func() *browser{
		"email": func() *browser { return f.proved(t, "by.email@example.com") },
		"google": func() *browser {
			b := f.invited(t)
			if got := b.google(t, person{sub: "sub-g", email: "by.google@example.com"}); got != outcomePage("join") {
				t.Fatalf("sent to %q", got)
			}
			return b
		},
	} {
		// One invitation each.
		f.exec(t, "UPDATE invitations SET accepted_at = NULL, accepted_by = NULL")
		b := prove()
		res, err := send(t.Context(), b, f.client.AcceptInvitation, &authv1.AcceptInvitationRequest{DisplayName: "X"})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// The Set-Cookie line without its value.
		for _, line := range res.Header().Values("Set-Cookie") {
			if rest, ok := strings.CutPrefix(line, auth.SessionCookie+"="); ok {
				_, attributes, _ := strings.Cut(rest, ";")
				session[name] = attributes
			}
		}
		if session[name] == "" {
			t.Fatalf("%s: no session cookie", name)
		}
		b.keep(res.Header())
		b.viewer(t)
		signedIn = append(signedIn, b)
	}
	if session["email"] != session["google"] {
		t.Errorf("session cookies differ: %q and %q", session["email"], session["google"])
	}
	// Both end after the same idle time.
	f.advance(auth.IdleTimeout)
	for _, b := range signedIn {
		if _, err := send(t.Context(), b, f.client.GetViewer, &authv1.GetViewerRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("after the idle time: %v", err)
		}
	}
}

// The app keeps nothing of Google's: its session neither extends nor ends the
// app's, and signing out asks Google for nothing.
func TestGoogle_02AC40_TheAppSessionIsItsOwn(t *testing.T) {
	f := newSignInFixture(t)
	b := f.browser()
	if got := b.google(t, gil); got != "/" {
		t.Fatalf("sent to %q", got)
	}
	// Those of the Google client, which is all that the app talks to it with.
	requests := f.idp.Requests()

	// Far beyond the life of Google's tokens.
	f.advance(29 * 24 * time.Hour)
	b.viewer(t)
	kept := b.clone()
	if _, err := send(t.Context(), b, f.client.SignOut, &authv1.SignOutRequest{}); err != nil {
		t.Fatalf("sign out: %v", err)
	}
	_, err := send(t.Context(), kept, f.client.GetViewer, &authv1.GetViewerRequest{})
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("after signing out: %v", err)
	}
	if got := f.idp.Requests(); got != requests {
		t.Errorf("%d requests to the provider after signing in", got-requests)
	}
}
