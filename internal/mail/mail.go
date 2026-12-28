// Package mail sends the emails of spec 02 ("Email"): from a background
// goroutine, one attempt with a deadline, no queue.
//
// Logs carry a fixed cause, the SMTP reply code and the user ID when there is
// one. Never the text of an error: a relay can quote the address in it.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"sync"
	"time"
)

// sendTimeout is the default bound of the one attempt to deliver a message.
const sendTimeout = 15 * time.Second

// Language of an email. The zero value is Spanish (spec 02, "Languages").
type Language int

const (
	Spanish Language = iota
	English
)

// Config says how to reach the relay.
type Config struct {
	// Addr is the host:port of the relay.
	Addr string
	// Username and Password are optional. They are only sent over TLS.
	Username string
	Password string
	// From is the sender, for example "Giftlist <no-reply@example.com>".
	From string
	// AllowPlaintext lets a message go to a relay that offers no STARTTLS
	// (local development only). STARTTLS is used whenever it is offered.
	AllowPlaintext bool
	// TLS is the base TLS configuration; nil means the system roots. The server
	// name is always taken from Addr.
	TLS *tls.Config
	// Timeout bounds one delivery attempt; 0 means 15 seconds.
	Timeout time.Duration
}

// Code is a one-time code to email.
type Code struct {
	To       string
	Code     string
	Validity time.Duration
	Language Language
	// UserID is only for the log; empty when the address has no user.
	UserID string
}

// Sender sends emails in the background.
type Sender struct {
	cfg    Config
	host   string
	from   *netmail.Address
	logger *slog.Logger
	now    func() time.Time

	// base is cancelled to abandon the sends in flight.
	base    context.Context
	abandon context.CancelFunc

	mu     sync.Mutex
	closed bool
	sends  sync.WaitGroup
}

// NewSender checks cfg. It does not connect: a relay that is down must not stop
// the server from starting.
func NewSender(cfg Config, logger *slog.Logger, now func() time.Time) (*Sender, error) {
	host, _, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return nil, errors.New("mail: the relay address must be host:port")
	}
	from, err := netmail.ParseAddress(cfg.From)
	if err != nil {
		return nil, errors.New("mail: the sender must be one email address")
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = sendTimeout
	}
	base, abandon := context.WithCancel(context.Background())
	return &Sender{
		cfg: cfg, host: host, from: from, logger: logger, now: now,
		base: base, abandon: abandon,
	}, nil
}

// SendCode starts sending a code and returns at once, so that the response does
// not wait for the relay. Whether it arrives is only logged.
func (s *Sender) SendCode(c Code) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		s.failed(c.UserID, &sendError{step: "shutdown"}, nil)
		return
	}
	s.sends.Go(func() {
		ctx, cancel := context.WithTimeout(s.base, s.cfg.Timeout)
		defer cancel()
		if err := s.send(ctx, c); err != nil {
			s.failed(c.UserID, err, ctx.Err())
		}
	})
}

// Close stops accepting messages and waits for the ones in flight until ctx
// ends; then it abandons them.
func (s *Sender) Close(ctx context.Context) {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()

	done := make(chan struct{})
	go func() {
		s.sends.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		s.abandon()
		<-done
	}
	s.abandon()
}

// sendError says which step failed. err is never logged.
type sendError struct {
	step string
	err  error
}

func (e *sendError) Error() string { return "mail: " + e.step + " failed" }
func (e *sendError) Unwrap() error { return e.err }

// failed logs a send that did not happen. ctxErr is that of the attempt: when
// its deadline closes the connection, the error only says it was closed.
func (s *Sender) failed(userID string, err, ctxErr error) {
	step, cause, code := "other", "error", 0
	var failure *sendError
	if errors.As(err, &failure) {
		step = failure.step
	}
	var reply *textproto.Error
	var netErr net.Error
	switch {
	case errors.As(err, &reply):
		cause, code = "rejected", reply.Code
	case s.base.Err() != nil:
		cause = "shutdown"
	case errors.Is(ctxErr, context.DeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout():
		cause = "timeout"
	}
	attrs := []any{"step", step, "cause", cause, "smtp_code", code}
	if userID != "" {
		attrs = append(attrs, "user_id", userID)
	}
	s.logger.Warn("mail not sent", attrs...)
}

// send is one delivery attempt. ctx bounds all of it: cancelling it closes the
// connection, which net/smtp has no other way to be told.
func (s *Sender) send(ctx context.Context, c Code) error {
	message, err := s.message(c)
	if err != nil {
		return &sendError{"compose", err}
	}

	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", s.cfg.Addr)
	if err != nil {
		return &sendError{"connect", err}
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	client, err := smtp.NewClient(conn, s.host)
	if err != nil {
		return &sendError{"greeting", err}
	}
	// Said on its own: Extension hides a failed hello, which would then read as
	// a relay without STARTTLS.
	if err := client.Hello("localhost"); err != nil {
		return &sendError{"hello", err}
	}
	encrypted, _ := client.Extension("STARTTLS")
	if encrypted {
		if err := client.StartTLS(s.tlsConfig()); err != nil {
			return &sendError{"starttls", err}
		}
	} else if !s.cfg.AllowPlaintext {
		return &sendError{step: "starttls"}
	}
	if s.cfg.Username != "" {
		if !encrypted {
			return &sendError{step: "auth"}
		}
		if err := client.Auth(smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.host)); err != nil {
			return &sendError{"auth", err}
		}
	}

	if err := client.Mail(s.from.Address); err != nil {
		return &sendError{"sender", err}
	}
	if err := client.Rcpt(c.To); err != nil {
		return &sendError{"recipient", err}
	}
	body, err := client.Data()
	if err != nil {
		return &sendError{"data", err}
	}
	if _, err := body.Write(message); err != nil {
		return &sendError{"data", err}
	}
	if err := body.Close(); err != nil {
		return &sendError{"data", err}
	}
	// The relay has the message: a failed goodbye does not matter.
	_ = client.Quit()
	return nil
}

func (s *Sender) tlsConfig() *tls.Config {
	cfg := &tls.Config{}
	if s.cfg.TLS != nil {
		cfg = s.cfg.TLS.Clone()
	}
	cfg.ServerName = s.host
	cfg.MinVersion = tls.VersionTLS12
	return cfg
}

// text is what an email says: the code and its validity, no link and no family
// data (spec 02, "Email").
func text(c Code) (subject, body string) {
	minutes := int(c.Validity.Minutes())
	if c.Language == English {
		return "Your Giftlist code", fmt.Sprintf(
			"Your code is %s\n\nIt is valid for %d minutes. If you did not ask for it, ignore this message.\n",
			c.Code, minutes)
	}
	return "Tu código de Giftlist", fmt.Sprintf(
		"Tu código es %s\n\nEs válido durante %d minutos. Si no lo has pedido, ignora este mensaje.\n",
		c.Code, minutes)
}

func (s *Sender) message(c Code) ([]byte, error) {
	subject, body := text(c)
	_, domain, _ := strings.Cut(s.from.Address, "@")

	var out bytes.Buffer
	for _, header := range [][2]string{
		{"From", s.from.String()},
		{"To", (&netmail.Address{Address: c.To}).String()},
		{"Subject", mime.QEncoding.Encode("utf-8", subject)},
		{"Date", s.now().Format(time.RFC1123Z)},
		{"Message-ID", "<" + rand.Text() + "@" + domain + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
	} {
		out.WriteString(header[0] + ": " + header[1] + "\r\n")
	}
	out.WriteString("\r\n")

	encoder := quotedprintable.NewWriter(&out)
	if _, err := encoder.Write([]byte(body)); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
