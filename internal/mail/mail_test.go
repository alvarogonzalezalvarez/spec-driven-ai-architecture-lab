package mail_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"io"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	netmail "net/mail"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/mail"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/mail/mailtest"
)

const (
	to   = "ann@example.com"
	code = "04718293"
	user = "00000000-0000-7000-8000-000000000001"
)

type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func newSender(t *testing.T, cfg mail.Config) (*mail.Sender, *logBuffer) {
	t.Helper()
	if cfg.From == "" {
		cfg.From = "Giftlist <no-reply@example.com>"
	}
	logs := &logBuffer{}
	s, err := mail.NewSender(cfg, slog.New(slog.NewJSONHandler(logs, nil)), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	return s, logs
}

// send delivers one code and waits for the attempt to end.
func send(t *testing.T, s *mail.Sender, language mail.Language) {
	t.Helper()
	s.SendCode(mail.Code{To: to, Code: code, Validity: 10 * time.Minute, Language: language, UserID: user})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	s.Close(ctx)
}

func received(t *testing.T, sink *mailtest.Sink) mailtest.Message {
	t.Helper()
	select {
	case m := <-sink.Messages:
		return m
	default:
		t.Fatal("no message arrived")
		return mailtest.Message{}
	}
}

// wantNothingSent checks that no part of the message left the process.
func wantNothingSent(t *testing.T, sink *mailtest.Sink) {
	t.Helper()
	for _, verb := range []string{"MAIL", "RCPT", "DATA", "AUTH"} {
		if slices.Contains(sink.Commands(), verb) {
			t.Errorf("the relay received %s: %v", verb, sink.Commands())
		}
	}
}

// wantCleanLog checks a failure was logged with the user ID and no secret.
func wantCleanLog(t *testing.T, logs *logBuffer, contains ...string) {
	t.Helper()
	got := logs.String()
	for _, want := range append(contains, `"msg":"mail not sent"`, user) {
		if !strings.Contains(got, want) {
			t.Errorf("log = %s, want %s", got, want)
		}
	}
	for _, secret := range []string{to, code, "relay-password"} {
		if strings.Contains(got, secret) {
			t.Errorf("log holds %q: %s", secret, got)
		}
	}
}

func TestMail_02AC27_TheEmailIsInTheAskedLanguage(t *testing.T) {
	for name, tc := range map[string]struct {
		language      mail.Language
		subject, body string
	}{
		"es":      {mail.Spanish, "Tu código de Giftlist", "Es válido durante 10 minutos"},
		"en":      {mail.English, "Your Giftlist code", "It is valid for 10 minutes"},
		"default": {mail.Language(0), "Tu código de Giftlist", "Es válido durante 10 minutos"},
	} {
		t.Run(name, func(t *testing.T) {
			sink := mailtest.Start(t, mailtest.Options{})
			s, logs := newSender(t, mail.Config{Addr: sink.Addr, AllowPlaintext: true})
			send(t, s, tc.language)

			got := received(t, sink)
			if got.From != "no-reply@example.com" || got.To != to {
				t.Errorf("envelope = %s -> %s", got.From, got.To)
			}
			message, err := netmail.ReadMessage(strings.NewReader(got.Data))
			if err != nil {
				t.Fatal(err)
			}
			subject, err := new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject"))
			if err != nil || subject != tc.subject {
				t.Errorf("subject = %q (err %v), want %q", subject, err, tc.subject)
			}
			raw, err := io.ReadAll(quotedprintable.NewReader(message.Body))
			if err != nil {
				t.Fatal(err)
			}
			body := string(raw)
			if !strings.Contains(body, code) || !strings.Contains(body, tc.body) {
				t.Errorf("body = %q, want the code and %q", body, tc.body)
			}
			// Spec 02, "Email": no link.
			if strings.Contains(body, "http") || strings.Contains(body, "/invite/") {
				t.Errorf("the body holds a link: %q", body)
			}
			if logs.String() != "" {
				t.Errorf("a delivery logged %s", logs.String())
			}
		})
	}
}

func TestMail_02AC26_WithoutSTARTTLSNothingIsSent(t *testing.T) {
	sink := mailtest.Start(t, mailtest.Options{})
	s, logs := newSender(t, mail.Config{Addr: sink.Addr})
	send(t, s, mail.Spanish)

	wantNothingSent(t, sink)
	wantCleanLog(t, logs, `"step":"starttls"`)
}

func TestMail_02AC26_STARTTLSIsUsedWheneverItIsOffered(t *testing.T) {
	for name, allowPlaintext := range map[string]bool{"required": false, "plaintext allowed": true} {
		t.Run(name, func(t *testing.T) {
			sink := mailtest.Start(t, mailtest.Options{STARTTLS: true})
			s, logs := newSender(t, mail.Config{
				Addr: sink.Addr, Username: "relay-user", Password: "relay-password",
				AllowPlaintext: allowPlaintext, TLS: &tls.Config{RootCAs: sink.Roots, MinVersion: tls.VersionTLS12},
			})
			send(t, s, mail.Spanish)

			got := received(t, sink)
			want := "PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00relay-user\x00relay-password"))
			if !got.TLS || got.Auth != want {
				t.Errorf("tls = %v, auth sent = %v; want both (log %s)", got.TLS, got.Auth != "", logs.String())
			}
		})
	}
}

// An unknown certificate is a failure, never a reason to go on in plain text.
func TestMail_02AC26_AnUntrustedCertificateStopsTheSend(t *testing.T) {
	sink := mailtest.Start(t, mailtest.Options{STARTTLS: true})
	s, logs := newSender(t, mail.Config{Addr: sink.Addr, AllowPlaintext: true})
	send(t, s, mail.Spanish)

	wantNothingSent(t, sink)
	wantCleanLog(t, logs, `"step":"starttls"`)
}

func TestMail_02AC26_CredentialsNeverGoInPlainText(t *testing.T) {
	sink := mailtest.Start(t, mailtest.Options{})
	s, logs := newSender(t, mail.Config{
		Addr: sink.Addr, Username: "relay-user", Password: "relay-password", AllowPlaintext: true,
	})
	send(t, s, mail.Spanish)

	wantNothingSent(t, sink)
	wantCleanLog(t, logs, `"step":"auth"`)
}

func TestMail_02AC26_ARefusalIsLoggedWithoutTheRelaysText(t *testing.T) {
	sink := mailtest.Start(t, mailtest.Options{Reject: true})
	s, logs := newSender(t, mail.Config{Addr: sink.Addr, AllowPlaintext: true})
	send(t, s, mail.Spanish)

	wantCleanLog(t, logs, `"step":"recipient"`, `"cause":"rejected"`, `"smtp_code":550`)
}

func TestMail_02AC26_AHangingRelayDelaysNeitherTheCallerNorTheShutdown(t *testing.T) {
	sink := mailtest.Start(t, mailtest.Options{Hang: true})
	s, logs := newSender(t, mail.Config{Addr: sink.Addr, AllowPlaintext: true})

	start := time.Now()
	s.SendCode(mail.Code{To: to, Code: code, Validity: 10 * time.Minute, UserID: user})
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("SendCode waited %v for the relay", elapsed)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start = time.Now()
	s.Close(ctx)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("Close took %v with a hanging relay", elapsed)
	}
	wantCleanLog(t, logs, `"cause":"shutdown"`)

	// Nothing is accepted after Close.
	s.SendCode(mail.Code{To: to, Code: code, UserID: user})
	if strings.Count(logs.String(), `"msg":"mail not sent"`) != 2 {
		t.Errorf("log = %s, want the second message refused", logs.String())
	}
}

func TestMail_02AC26_AnUnreachableRelayIsLoggedWithoutTheAddress(t *testing.T) {
	s, logs := newSender(t, mail.Config{Addr: "127.0.0.1:1", AllowPlaintext: true})
	send(t, s, mail.Spanish)

	wantCleanLog(t, logs, `"step":"connect"`)
}

func TestMail_02AC26_AnAttemptThatExpiresIsLoggedAsATimeout(t *testing.T) {
	sink := mailtest.Start(t, mailtest.Options{Hang: true})
	s, logs := newSender(t, mail.Config{Addr: sink.Addr, AllowPlaintext: true, Timeout: 200 * time.Millisecond})
	send(t, s, mail.Spanish)

	wantCleanLog(t, logs, `"step":"greeting"`, `"cause":"timeout"`)
}

func TestMail_02AC26_ARefusedHelloIsNotReportedAsMissingSTARTTLS(t *testing.T) {
	sink := mailtest.Start(t, mailtest.Options{RefuseHello: true})
	s, logs := newSender(t, mail.Config{Addr: sink.Addr})
	send(t, s, mail.Spanish)

	wantNothingSent(t, sink)
	wantCleanLog(t, logs, `"step":"hello"`, `"cause":"rejected"`, `"smtp_code":554`)
}
