package auth

import (
	"strings"
	"testing"
)

func TestAddress_02AC22_OnlyOnePrintableAddressIsAccepted(t *testing.T) {
	for in, want := range map[string]string{
		"  Ann.Lee+gifts@Example.COM \n": "ann.lee+gifts@example.com",
		"josé@example.com":               "josé@example.com",
	} {
		if got, err := normalizeAddress(in); err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}
	for name, in := range map[string]string{
		"empty":            "",
		"no domain":        "ann",
		"two addresses":    "ann@example.com, bob@example.com",
		"with a name":      "Ann <ann@example.com>",
		"angle brackets":   "<ann@example.com>",
		"newline inside":   "ann@example.com\r\nbcc: eve@example.com",
		"zero width space": "an\u200bn@example.com",
		"bidi override":    "an\u202en@example.com",
		"invalid UTF-8":    "ann\xff@example.com",
		"too long":         strings.Repeat("a", 243) + "@example.com",
	} {
		if got, err := normalizeAddress(in); err == nil {
			t.Errorf("%s: accepted %q", name, got)
		}
	}
}
