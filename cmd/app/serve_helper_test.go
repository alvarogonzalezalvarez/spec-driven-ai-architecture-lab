package main

import (
	"bytes"
	"io"
	"regexp"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/server"
)

// syncBuffer is a bytes.Buffer that the server goroutine can write while the
// test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// listening matches the structured log line serve writes once it accepts
// connections; it is logged after the signal handler is installed.
var listening = regexp.MustCompile(`"msg":"listening","addr":"([^"]+)"`)

// startServe runs `app serve` in a goroutine and returns once the server logs
// that it is listening, which makes sending it a signal deterministic: the
// signal handler is already installed by then. terminate sends SIGTERM to this
// process (the server's handler catches it) and returns the exit code of run.
func startServe(t *testing.T, vars map[string]string) (addr string, terminate func() int) {
	t.Helper()
	logs := &syncBuffer{}
	done := make(chan int, 1)
	go func() { done <- run([]string{"serve"}, env(vars), io.Discard, logs) }()

	deadline := time.After(15 * time.Second)
	for addr == "" {
		if m := listening.FindStringSubmatch(logs.String()); m != nil {
			addr = m[1]
			break
		}
		select {
		case code := <-done:
			t.Fatalf("serve exited with %d before listening; logs: %s", code, logs.String())
		case <-deadline:
			t.Fatalf("serve did not start listening in time; logs: %s", logs.String())
		case <-time.After(10 * time.Millisecond):
		}
	}

	return addr, func() int {
		t.Helper()
		if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
			t.Fatalf("send SIGTERM: %v", err)
		}
		select {
		case code := <-done:
			return code
		case <-time.After(server.ShutdownTimeout + 5*time.Second):
			t.Fatalf("serve did not exit after SIGTERM; logs: %s", logs.String())
			return -1
		}
	}
}
