// Package mailtest is an in-process SMTP relay for tests (spec 02, decision
// 14). It speaks just enough of the protocol for net/smtp, and can be made to
// refuse, hang or offer STARTTLS. Only test files import it.
package mailtest

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// Options chooses how the relay behaves. The zero value accepts everything in
// plain text.
type Options struct {
	// STARTTLS offers STARTTLS with a certificate that Roots trusts.
	STARTTLS bool
	// Reject answers RCPT TO with 550, quoting the address as relays do.
	Reject bool
	// RefuseHello answers EHLO and HELO with 554.
	RefuseHello bool
	// Hang accepts the connection and never says anything.
	Hang bool
}

// Message is one delivery the relay accepted.
type Message struct {
	From string
	To   string
	// Data is the message as sent, headers included.
	Data string
	// TLS reports whether it came over TLS, and Auth holds the argument of the
	// AUTH command, empty when there was none.
	TLS  bool
	Auth string
}

// Sink is a running relay.
type Sink struct {
	// Addr is its host:port.
	Addr string
	// Roots trusts its certificate.
	Roots *x509.CertPool
	// Messages receives every accepted delivery.
	Messages chan Message

	options Options
	tls     *tls.Config

	mu       sync.Mutex
	commands []string
}

// Start runs a relay until the test ends.
func Start(t *testing.T, options Options) *Sink {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("mailtest: listen: %v", err)
	}
	s := &Sink{Addr: ln.Addr().String(), Messages: make(chan Message, 100), options: options}
	s.tls, s.Roots = certificate(t)

	var (
		mu     sync.Mutex
		conns  []net.Conn
		served sync.WaitGroup
	)
	served.Go(func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
			if !options.Hang {
				served.Go(func() { s.serve(conn) })
			}
		}
	})
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
		served.Wait()
	})
	return s
}

// Commands lists the verbs received, in order, from every connection.
func (s *Sink) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...)
}

func (s *Sink) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	reply := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	reply("220 sink ESMTP")

	var message Message
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		verb, argument, _ := strings.Cut(line, " ")
		verb = strings.ToUpper(verb)
		s.mu.Lock()
		s.commands = append(s.commands, verb)
		s.mu.Unlock()

		switch verb {
		case "EHLO", "HELO":
			if s.options.RefuseHello {
				reply("554 go away")
				continue
			}
			if s.options.STARTTLS && !message.TLS {
				reply("250-sink")
				reply("250 STARTTLS")
			} else {
				reply("250-sink")
				reply("250 AUTH PLAIN")
			}
		case "STARTTLS":
			reply("220 go ahead")
			secure := tls.Server(conn, s.tls)
			if err := secure.Handshake(); err != nil {
				return
			}
			conn, r = secure, bufio.NewReader(secure)
			message.TLS = true
		case "AUTH":
			message.Auth = argument
			reply("235 ok")
		case "MAIL":
			message.From = between(argument)
			reply("250 ok")
		case "RCPT":
			message.To = between(argument)
			if s.options.Reject {
				reply("550 5.1.1 <" + message.To + "> unknown user")
				continue
			}
			reply("250 ok")
		case "DATA":
			reply("354 send it")
			var data strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				data.WriteString(strings.TrimPrefix(l, "."))
			}
			message.Data = data.String()
			s.Messages <- message
			reply("250 ok")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("250 ok")
		}
	}
}

// between returns what is inside the angle brackets of "FROM:<a@b>".
func between(argument string) string {
	_, after, _ := strings.Cut(argument, "<")
	address, _, _ := strings.Cut(after, ">")
	return address
}

// certificate makes a throwaway certificate for 127.0.0.1.
func certificate(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("mailtest: key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("mailtest: certificate: %v", err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("mailtest: parse the certificate: %v", err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	return &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MinVersion:   tls.VersionTLS12,
	}, roots
}
