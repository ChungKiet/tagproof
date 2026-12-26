package alert

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"time"
)

const (
	mailScheme    = "mailto:"
	maxRecipients = 5
	mailTimeout   = 30 * time.Second
)

// MailTarget is the address form Sender.Send takes for email. to is a list from ParseEmails.
func MailTarget(to string) string { return mailScheme + to }

// ErrNoMail means that this server was started without an outgoing mail server.
var ErrNoMail = errors.New("email is not set up on this server")

// Mailer sends alerts through an outgoing mail server (SMTP).
type Mailer struct {
	Host, Port string
	User, Pass string // empty: no sign-in
	From       string // "TagProof <alerts@example.com>" or just the address
	TLS        *tls.Config
}

// MailerFromEnv reads TAGPROOF_SMTP_HOST, _PORT, _USER, _PASSWORD and _FROM. nil: no host was given.
func MailerFromEnv() (*Mailer, error) {
	m := &Mailer{Host: os.Getenv("TAGPROOF_SMTP_HOST"), Port: os.Getenv("TAGPROOF_SMTP_PORT"), User: os.Getenv("TAGPROOF_SMTP_USER"),
		Pass: os.Getenv("TAGPROOF_SMTP_PASSWORD"), From: os.Getenv("TAGPROOF_SMTP_FROM")}
	if m.Host == "" {
		return nil, nil
	}
	if m.Port == "" {
		m.Port = "587"
	}
	if m.From == "" {
		m.From = m.User
	}
	if _, err := mail.ParseAddress(m.From); err != nil {
		return nil, errors.New("TAGPROOF_SMTP_FROM must be the email address alerts are sent from")
	}
	return m, nil
}

// ParseEmails checks a list of addresses separated by commas and returns it in one form: "a@x.com, b@y.com".
func ParseEmails(raw string) (string, error) {
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		a, err := mail.ParseAddress(part)
		// Only the plain form: no "Name <address>", no quoted or odd local parts that could carry other headers.
		if err != nil || a.Address != part || len(part) > 254 || strings.ContainsAny(part, "\"<>()[]\\;: \t\r\n") || !strings.Contains(part[strings.LastIndexByte(part, '@')+1:], ".") {
			if r := []rune(part); len(r) > 80 {
				part = string(r[:80]) + "…"
			}
			return "", fmt.Errorf("%q is not an email address", part)
		}
		out = append(out, part)
	}
	if len(out) > maxRecipients {
		return "", fmt.Errorf("alerts can go to %d email addresses at most", maxRecipients)
	}
	return strings.Join(out, ", "), nil
}

func (m *Mailer) message(to string, ev *Event, now time.Time) []byte {
	from, _ := mail.ParseAddress(m.From)
	text := strings.ReplaceAll(ev.Text, "*", "") // *bold* in Slack
	subject, _, _ := strings.Cut(text, "\n")
	subject, _, _ = strings.Cut(subject, " · http")
	if r := []rune(subject); len(r) > 150 {
		subject = string(r[:150]) + "…"
	}
	id := ev.DeliveryID // the same on every try: mail programs show a repeated message once
	if id == "" {
		b := make([]byte, 12)
		_, _ = rand.Read(b)
		id = hex.EncodeToString(b)
	}
	domain := from.Address[strings.LastIndexByte(from.Address, '@')+1:]

	var b bytes.Buffer
	for _, h := range [][2]string{
		{"From", from.String()}, {"To", to}, {"Subject", mime.QEncoding.Encode("utf-8", subject)},
		{"Date", now.Format(time.RFC1123Z)}, {"Message-ID", "<" + id + "@" + domain + ">"},
		{"Auto-Submitted", "auto-generated"}, {"MIME-Version", "1.0"},
		{"Content-Type", `text/plain; charset="utf-8"`}, {"Content-Transfer-Encoding", "quoted-printable"},
	} {
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	if ev.StopURL != "" {
		b.WriteString("List-Unsubscribe: <" + ev.StopURL + ">\r\n")
		if strings.HasPrefix(ev.StopURL, "https://") { // the button of the mail program (RFC 8058)
			b.WriteString("List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n")
		}
	}
	b.WriteString("\r\n")
	body := strings.ReplaceAll(text, "\n• ", "\n\n- ")
	if ev.ReportURL != "" && !strings.Contains(body, ev.ReportURL) {
		body += "\n\n" + ev.ReportURL
	}
	if ev.Foot != "" {
		body += "\n\n-- \n" + ev.Foot + "\n"
	} else {
		if ev.ReportURL != "" {
			body += "\n\nThe page behind the link asks for a sign-in."
		}
		body += "\n\n-- \nSent by TagProof for " + ev.Project + ". "
		if ev.StopURL != "" {
			body += "To stop these messages: " + ev.StopURL + "\n"
		} else {
			body += "To stop these messages, ask the person who runs the checks.\n"
		}
	}
	q := quotedprintable.NewWriter(&b)
	_, _ = q.Write([]byte(strings.ReplaceAll(body, "\n", "\r\n")))
	_ = q.Close()
	return b.Bytes()
}

// Send delivers one alert to a list from ParseEmails. A password is never sent over a connection that is not encrypted.
func (m *Mailer) Send(ctx context.Context, to string, ev *Event) error {
	from, err := mail.ParseAddress(m.From)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()
	conf := &tls.Config{}
	if m.TLS != nil {
		conf = m.TLS.Clone()
	}
	conf.ServerName = m.Host
	addr := net.JoinHostPort(m.Host, m.Port)
	var conn net.Conn
	if m.Port == "465" { // encrypted from the first byte
		conn, err = (&tls.Dialer{Config: conf}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("mail server not reached: %w", err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	c, err := smtp.NewClient(conn, m.Host)
	if err != nil {
		return fmt.Errorf("mail server: %w", err)
	}
	defer c.Close()
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(conf); err != nil {
			return fmt.Errorf("mail server encryption: %w", err)
		}
	}
	if m.User != "" {
		if err := c.Auth(smtp.PlainAuth("", m.User, m.Pass, m.Host)); err != nil {
			return fmt.Errorf("mail server sign-in: %w", err)
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return fmt.Errorf("mail server refused the sender: %w", err)
	}
	for _, a := range strings.Split(to, ", ") {
		if err := c.Rcpt(a); err != nil {
			return fmt.Errorf("mail server refused %s: %w", a, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("mail server: %w", err)
	}
	if _, err := w.Write(m.message(to, ev, time.Now())); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mail server refused the message: %w", err)
	}
	_ = c.Quit() // accepted already
	return nil
}
