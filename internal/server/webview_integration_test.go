//go:build integration

package server_test

import (
	"testing"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
)

const (
	androidWebview = "Mozilla/5.0 (Linux; Android 16; Pixel 9; wv) AppleWebKit/537.36 Instagram"
	iosWebview     = "Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148"

	inviteIntent = "intent://app.example.test/invite/" + inviteLink +
		"#Intent;scheme=https;action=android.intent.action.VIEW;" +
		"S.browser_fallback_url=https%3A%2F%2Fapp.example.test%2Finvite%2F" + inviteLink + ";end"
	homeIntent = "intent://app.example.test/#Intent;scheme=https;action=android.intent.action.VIEW;" +
		"S.browser_fallback_url=https%3A%2F%2Fapp.example.test%2F;end"
)

func TestOptions_02AC66_OnlyAWebviewGetsTheLinks(t *testing.T) {
	f := newSignInFixture(t)
	invite := appURL + "/invite/" + inviteLink
	for name, tc := range map[string]struct {
		userAgent string
		invited   bool
		link      string
		intent    string
	}{
		"a browser":                     {userAgent: "Mozilla/5.0 Safari/537.36", invited: true},
		"android, invited":              {userAgent: androidWebview, invited: true, link: invite, intent: inviteIntent},
		"ios, invited":                  {userAgent: iosWebview, invited: true, link: invite},
		"android without an invitation": {userAgent: androidWebview, link: appURL + "/", intent: homeIntent},
	} {
		b := f.browser()
		if tc.invited {
			b = f.invited(t)
		}
		b.userAgent = tc.userAgent
		o := b.options(t)
		if o.GetEmbeddedWebview() != (tc.link != "") || o.GetOpenInBrowserUrl() != tc.link ||
			o.GetAndroidIntentUrl() != tc.intent {
			t.Errorf("%s: %v", name, o)
		}
	}

	// The cookie outlives the invitation: its token must stay in it.
	b := f.invited(t)
	b.userAgent = androidWebview
	f.exec(t, "UPDATE invitations SET revoked_at = now()")
	if o := b.options(t); o.GetOpenInBrowserUrl() != appURL+"/" || o.GetAndroidIntentUrl() != homeIntent {
		t.Errorf("a revoked invitation: %v", o)
	}
}

func TestOptions_02AC66_TheGoogleNameOnlyWhileJoining(t *testing.T) {
	f := newSignInFixture(t)
	b := f.invited(t)
	if got := b.options(t).GetSuggestedName(); got != "" {
		t.Errorf("before the proof: %q", got)
	}
	b.google(t, newcomer)
	if got := b.options(t).GetSuggestedName(); got != "New Person" {
		t.Errorf("while joining: %q", got)
	}
	// Without an invitation there is no join to prefill.
	delete(b.cookies, auth.InviteCookie)
	if got := b.options(t).GetSuggestedName(); got != "" {
		t.Errorf("without an invitation: %q", got)
	}
}

func TestSignIn_02AC65_UsingAnotherAccountKeepsTheInvitation(t *testing.T) {
	f := newSignInFixture(t)
	for name, start := range map[string]func() *browser{
		"a join": func() *browser {
			b := f.invited(t)
			b.google(t, newcomer)
			return b
		},
		"a link with its code": func() *browser {
			b := f.invited(t)
			b.google(t, annAtGoogle)
			b.ask(t, "")
			return b
		},
	} {
		b := start()
		if b.cookies[auth.PendingCookie] == "" {
			t.Fatalf("%s: nothing waits", name)
		}
		rows, codes := f.count(t, everyRow), f.count(t, "SELECT count(*) FROM login_codes")
		if _, err := send(t.Context(), b, f.client.CancelPendingStep, &authv1.CancelPendingStepRequest{}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b.cookies[auth.PendingCookie] != "" || b.cookies[auth.OTPCookie] != "" || b.cookies[auth.InviteCookie] == "" {
			t.Errorf("%s: cookies %v", name, b.cookies)
		}
		if f.count(t, everyRow) != rows || f.count(t, "SELECT count(*) FROM login_codes") != codes {
			t.Errorf("%s: the database changed", name)
		}
		if o := b.options(t); !o.GetInvitationPending() || o.GetPendingStep() != authv1.PendingStep_PENDING_STEP_UNSPECIFIED ||
			o.GetCodeAddress() != "" {
			t.Errorf("%s: %v", name, o)
		}
	}
}
