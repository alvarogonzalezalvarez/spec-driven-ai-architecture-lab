package db_test

import (
	"strings"
	"testing"
	"time"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/platform/db"
)

const marker = "SECRETPW"

// The pool must not dial at creation: the server has to start, and Check has to
// answer NOT_SERVING, while the database is down (spec 01, section 3).
func TestPool_DoesNotConnectAtCreation(t *testing.T) {
	start := time.Now()
	pool, err := db.NewPool(t.Context(), "postgres://giftlist_app:"+marker+"@127.0.0.1:1/db?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("NewPool took %v, want it to return without connecting", elapsed)
	}
}

func TestPool_AC11_InvalidDSNErrorDoesNotEchoIt(t *testing.T) {
	_, err := db.NewPool(t.Context(), "postgres://giftlist_app:"+marker+"@127.0.0.1:not-a-port/db")
	if err == nil {
		t.Fatal("want an error for a malformed DSN")
	}
	for _, s := range []string{marker, "127.0.0.1", "giftlist_app"} {
		if strings.Contains(err.Error(), s) {
			t.Errorf("error leaks %q: %v", s, err)
		}
	}
}
