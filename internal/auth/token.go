// Package auth implements the authentication of spec 02: sessions, invitations,
// the email-code pathway and the OpenID Connect side of the Google one.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
)

// tokenBytes is 256 bits (spec 02, AC-02).
const tokenBytes = 32

// newToken returns an opaque random token and the hash that is stored for it.
// Only the hash is ever written to the database.
func newToken() (token string, hash []byte) {
	b := make([]byte, tokenBytes)
	// crypto/rand.Read never returns an error: it panics if the system has no
	// randomness.
	_, _ = rand.Read(b)
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, hashToken(token)
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
