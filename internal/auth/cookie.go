package auth

import (
	"net/http"
	"time"
)

// Cookie names (spec 02, "Cookies"). The __Host- prefix requires Secure,
// Path=/ and no Domain.
const (
	SessionCookie = "__Host-session"
	InviteCookie  = "__Host-invite"
	OTPCookie     = "__Host-otp"
	PendingCookie = "__Host-pending"
	OIDCCookie    = "__Host-oidc"
)

func hostCookie(name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
}

// NewSessionCookie carries token until the session's absolute lifetime ends.
func NewSessionCookie(token string, expiresIn time.Duration) *http.Cookie {
	// MaxAge 0 would make a cookie that lasts as long as the browser.
	return hostCookie(SessionCookie, token, max(1, int(expiresIn.Seconds())))
}

// ClearCookie removes one of the __Host- cookies from the browser.
func ClearCookie(name string) *http.Cookie {
	return hostCookie(name, "", -1)
}
