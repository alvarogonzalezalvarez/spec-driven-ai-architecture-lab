package auth

import (
	"net/url"
	"slices"
	"strings"
)

// Embedded webviews (spec 02, "Embedded webviews"): the browser inside another
// app, where Google sign-in is not offered. A heuristic on the User-Agent.

// webviewMarkers are what a webview, or the app around it, adds to it.
var webviewMarkers = []string{"; wv)", "FBAN/", "FBAV/", "Instagram", "Line/", "WhatsApp"}

func embeddedWebview(userAgent string) bool {
	if slices.ContainsFunc(webviewMarkers, func(marker string) bool { return strings.Contains(userAgent, marker) }) {
		return true
	}
	// On iOS a real browser says "Safari/".
	apple := strings.Contains(userAgent, "iPhone") || strings.Contains(userAgent, "iPad")
	return apple && !strings.Contains(userAgent, "Safari/")
}

// androidIntent is link as a URL that Android opens in the default browser; it
// names no package.
func androidIntent(link string) string {
	scheme, rest, ok := strings.Cut(link, "://")
	if !ok {
		return ""
	}
	return "intent://" + rest + "#Intent;scheme=" + scheme + ";action=android.intent.action.VIEW;" +
		"S.browser_fallback_url=" + url.QueryEscape(link) + ";end"
}
