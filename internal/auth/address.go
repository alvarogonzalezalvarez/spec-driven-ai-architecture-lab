package auth

import (
	"errors"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrAddress means the text is not an address that a code can be sent to.
var ErrAddress = errors.New("invalid email address")

// maxAddressBytes is the longest address that SMTP can carry.
const maxAddressBytes = 254

// normalizeAddress returns the form an address is stored and compared in:
// trimmed and lowercased, with no dot or plus-tag normalisation (ADR-003). It
// refuses unprintable characters and anything that is not one bare address
// (spec 02, AC-22).
func normalizeAddress(s string) (string, error) {
	// Checked first: ToLower would replace invalid bytes with a printable rune.
	if !utf8.ValidString(s) {
		return "", ErrAddress
	}
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) > maxAddressBytes || strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", ErrAddress
	}
	parsed, err := mail.ParseAddress(s)
	if err != nil || parsed.Address != s {
		return "", ErrAddress
	}
	return s, nil
}
