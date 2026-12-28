package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Sealer encrypts the cookies that carry data (spec 02, "Cookies"):
// AES-256-GCM with the cookie name as additional data and the expiry inside the
// ciphertext, so that neither the browser nor a later time can change it.
type Sealer struct {
	aead cipher.AEAD
	now  func() time.Time
}

// errSealed is every way a sealed value can be unusable.
var errSealed = errors.New("not a valid sealed value")

// sealed is what the ciphertext holds.
type sealed struct {
	// Expires is in Unix seconds.
	Expires int64  `json:"e"`
	Data    []byte `json:"d"`
}

// NewSealer returns a sealer for a 32-byte key.
func NewSealer(key []byte, now func() time.Time) (*Sealer, error) {
	if len(key) != 32 {
		return nil, errors.New("auth: the cookie key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("auth: cookie cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("auth: cookie cipher: %w", err)
	}
	return &Sealer{aead: aead, now: now}, nil
}

// Seal returns data as the value of the cookie called name, usable for ttl.
func (s *Sealer) Seal(name string, data []byte, ttl time.Duration) string {
	// A struct of an integer and bytes always marshals.
	plain, _ := json.Marshal(sealed{Expires: s.now().Add(ttl).Unix(), Data: data})
	// A random nonce in front of the ciphertext. crypto/rand.Read never fails.
	nonce := make([]byte, s.aead.NonceSize())
	_, _ = rand.Read(nonce)
	return base64.RawURLEncoding.EncodeToString(s.aead.Seal(nonce, nonce, plain, []byte(name)))
}

// Open returns the data of a value that Seal made for name and that has not
// expired.
func (s *Sealer) Open(name, value string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(raw) < s.aead.NonceSize() {
		return nil, errSealed
	}
	nonce, ciphertext := raw[:s.aead.NonceSize()], raw[s.aead.NonceSize():]
	plain, err := s.aead.Open(nil, nonce, ciphertext, []byte(name))
	if err != nil {
		return nil, errSealed
	}
	var content sealed
	if err := json.Unmarshal(plain, &content); err != nil || !s.now().Before(time.Unix(content.Expires, 0)) {
		return nil, errSealed
	}
	return content.Data, nil
}
