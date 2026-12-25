package testutil

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// SMTP is a small mail server that keeps what it is given.
type SMTP struct {
	Host, Port string
	Trust      *tls.Config // accepts its certificate; nil without encryption
	Refuse     string      // a recipient it does not take

	mu    sync.Mutex
	Mails []Mail
}

type Mail struct {
	Encrypted bool
	Auth      string
	From      string
	To        []string
	Data      string
}

func (s *SMTP) Got() []Mail {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Mail(nil), s.Mails...)
}

func NewSMTP(t *testing.T, encrypt bool) *SMTP {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	s := &SMTP{}
	s.Host, s.Port, _ = net.SplitHostPort(ln.Addr().String())
	var conf *tls.Config
	if encrypt {
		h := httptest.NewUnstartedServer(nil) // lends its certificate for 127.0.0.1
		h.StartTLS()
		t.Cleanup(h.Close)
		conf = &tls.Config{Certificates: h.TLS.Certificates}
		pool := x509.NewCertPool()
		pool.AddCert(h.Certificate())
		s.Trust = &tls.Config{RootCAs: pool}
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c, conf)
		}
	}()
	return s
}

func (s *SMTP) serve(c net.Conn, conf *tls.Config) {
	defer func() { c.Close() }()
	r := bufio.NewReader(c)
	say := func(l string) { _, _ = c.Write([]byte(l + "\r\n")) }
	var m Mail
	say("220 test")
	for {
		l, err := r.ReadString('\n')
		if err != nil {
			return
		}
		l = strings.TrimSpace(l)
		switch up := strings.ToUpper(l); {
		case strings.HasPrefix(up, "EHLO"):
			if conf != nil && !m.Encrypted {
				say("250-test")
				say("250 STARTTLS")
			} else {
				say("250-test")
				say("250 AUTH PLAIN")
			}
		case up == "STARTTLS":
			say("220 go")
			tc := tls.Server(c, conf)
			if tc.Handshake() != nil {
				return
			}
			c, r, m.Encrypted = tc, bufio.NewReader(tc), true
		case strings.HasPrefix(up, "AUTH"):
			m.Auth = l
			say("235 ok")
		case strings.HasPrefix(up, "MAIL FROM:"):
			m.From = l[10:]
			say("250 ok")
		case strings.HasPrefix(up, "RCPT TO:"):
			if s.Refuse != "" && strings.Contains(l, s.Refuse) {
				say("550 no such user")
				continue
			}
			m.To = append(m.To, l[8:])
			say("250 ok")
		case up == "DATA":
			say("354 go")
			var b strings.Builder
			for {
				d, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if d == ".\r\n" {
					break
				}
				b.WriteString(d)
			}
			m.Data = b.String()
			s.mu.Lock()
			s.Mails = append(s.Mails, m)
			s.mu.Unlock()
			say("250 ok")
		case up == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}
