package auth

import "testing"

func TestWebview_02AC44_DetectedFromTheUserAgent(t *testing.T) {
	const (
		android = "Mozilla/5.0 (Linux; Android 16; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) "
		iphone  = "Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) "
		ipad    = "Mozilla/5.0 (iPad; CPU OS 19_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) "
	)
	for name, tc := range map[string]struct {
		userAgent string
		want      bool
	}{
		"android webview":   {"Mozilla/5.0 (Linux; Android 16; Pixel 9; wv) AppleWebKit/537.36 Chrome/140.0", true},
		"facebook":          {iphone + "Mobile/15E148 [FBAN/FBIOS;FBAV/500.0]", true},
		"facebook version":  {android + "Chrome/140.0 [FB_IAB/FB4A;FBAV/500.0;]", true},
		"instagram":         {android + "Chrome/140.0 Mobile Instagram 400.0", true},
		"line":              {iphone + "Mobile/15E148 Safari/604.1 Line/15.0", true},
		"whatsapp":          {iphone + "Mobile/15E148 WhatsApp/25.1", true},
		"iphone app":        {iphone + "Mobile/15E148", true},
		"ipad app":          {ipad + "Mobile/15E148", true},
		"iphone safari":     {iphone + "Version/19.0 Mobile/15E148 Safari/604.1", false},
		"ipad safari":       {ipad + "Version/19.0 Mobile/15E148 Safari/604.1", false},
		"android chrome":    {android + "Chrome/140.0 Mobile Safari/537.36", false},
		"desktop":           {"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/140.0 Safari/537.36", false},
		"no user agent":     {"", false},
		"linear is no line": {"Linear/1.0", false},
	} {
		if got := embeddedWebview(tc.userAgent); got != tc.want {
			t.Errorf("%s: embedded = %t, want %t", name, got, tc.want)
		}
	}
}

func TestWebview_02AC66_TheIntentLinkOpensTheSameURL(t *testing.T) {
	got := androidIntent("https://gifts.example.test/invite/abc")
	want := "intent://gifts.example.test/invite/abc#Intent;scheme=https;action=android.intent.action.VIEW;" +
		"S.browser_fallback_url=https%3A%2F%2Fgifts.example.test%2Finvite%2Fabc;end"
	if got != want {
		t.Errorf("intent = %q, want %q", got, want)
	}
}
