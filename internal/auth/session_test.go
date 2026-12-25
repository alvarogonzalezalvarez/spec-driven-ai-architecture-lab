package auth

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"testing"
	"time"
)

func TestSession_02AC02_TokenIs256RandomBitsAndOnlyItsHashIsKept(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		token, hash := newToken()
		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || len(raw) != 32 {
			t.Fatalf("token decodes to %d bytes (err %v), want 32", len(raw), err)
		}
		if seen[token] {
			t.Fatal("a token repeated")
		}
		seen[token] = true
		if len(hash) != 32 || bytes.Equal(hash, raw) || !bytes.Equal(hash, hashToken(token)) {
			t.Fatal("the stored value is not the SHA-256 of the token")
		}
	}
}

func TestSession_02AC02_CookieAttributes(t *testing.T) {
	c := NewSessionCookie("tok", time.Hour)
	if c.Name != "__Host-session" || c.Path != "/" || c.Domain != "" || !c.Secure || !c.HttpOnly ||
		c.SameSite != http.SameSiteLaxMode || c.MaxAge != 3600 {
		t.Fatalf("cookie = %s", c)
	}
	if got := ClearCookie(SessionCookie); got.MaxAge >= 0 || got.Value != "" || !got.Secure {
		t.Fatalf("clearing cookie = %s", got)
	}
	if got := NewSessionCookie("tok", 0); got.MaxAge != 1 {
		t.Fatalf("Max-Age at the very end = %d, want 1 (0 would outlive the session)", got.MaxAge)
	}
}

func TestSession_02AC02_FreshForTenMinutes(t *testing.T) {
	verified := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	v := Viewer{FreshAt: verified}

	until, fresh := v.FreshUntil(verified.Add(10*time.Minute - time.Second))
	if !fresh || !until.Equal(verified.Add(10*time.Minute)) {
		t.Errorf("just under 10 minutes: fresh = %v until %v", fresh, until)
	}
	if _, fresh := v.FreshUntil(verified.Add(10 * time.Minute)); fresh {
		t.Error("still fresh at 10 minutes")
	}
	if _, fresh := (Viewer{}).FreshUntil(verified); fresh {
		t.Error("a session that never verified a code is fresh")
	}
}
