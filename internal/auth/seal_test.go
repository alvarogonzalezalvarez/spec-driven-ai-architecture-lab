package auth

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestSeal_02AC13_OnlyTheSameCookieBeforeItExpiresOpens(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	sealer, err := NewSealer(bytes.Repeat([]byte("k"), 32), clock)
	if err != nil {
		t.Fatal(err)
	}
	value := sealer.Seal(InviteCookie, []byte("s3cr3t-token"), 30*time.Minute)
	if strings.Contains(value, "s3cr3t") || value == sealer.Seal(InviteCookie, []byte("s3cr3t-token"), 30*time.Minute) {
		t.Errorf("value = %s, want ciphertext with a fresh nonce", value)
	}

	now = now.Add(30*time.Minute - time.Second)
	if data, err := sealer.Open(InviteCookie, value); err != nil || string(data) != "s3cr3t-token" {
		t.Fatalf("Open = %q, %v", data, err)
	}

	other, err := NewSealer(bytes.Repeat([]byte("o"), 32), clock)
	if err != nil {
		t.Fatal(err)
	}
	tampered := []byte(value)
	tampered[len(tampered)/2] ^= 1
	for name, open := range map[string]func() ([]byte, error){
		"another cookie name": func() ([]byte, error) { return sealer.Open(OTPCookie, value) },
		"another key":         func() ([]byte, error) { return other.Open(InviteCookie, value) },
		"changed":             func() ([]byte, error) { return sealer.Open(InviteCookie, string(tampered)) },
		"empty":               func() ([]byte, error) { return sealer.Open(InviteCookie, "") },
		"not base64":          func() ([]byte, error) { return sealer.Open(InviteCookie, "!!") },
		"too short":           func() ([]byte, error) { return sealer.Open(InviteCookie, "AAAA") },
	} {
		if data, err := open(); err == nil {
			t.Errorf("%s: opened %q", name, data)
		}
	}

	now = now.Add(time.Second)
	if _, err := sealer.Open(InviteCookie, value); err == nil {
		t.Error("an expired value opened")
	}
	if _, err := NewSealer([]byte("short"), clock); err == nil {
		t.Error("a short key was accepted")
	}
}
