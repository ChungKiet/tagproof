package alert

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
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

// Mailer sends alerts through an outgoing mail server (SMTP), or, where the ports for that are closed, by handing them to a
// web address that sends them (deploy/gmail-relay.gs).
type Mailer struct {
	URL, Secret string // set: used in place of the mail server
	Client      *http.Client

	Host, Port string
	User, Pass string // empty: no sign-in
	From       string // "TagProof <alerts@example.com>" or just the address
	TLS        *tls.Config
}

// MailerFromEnv reads TAGPROOF_SMTP_HOST, _PORT, _USER, _PASSWORD and _FROM, or TAGPROOF_MAIL_URL and _SECRET. nil: neither
// is given.
func MailerFromEnv() (*Mailer, error) {
	m := &Mailer{Host: os.Getenv("TAGPROOF_SMTP_HOST"), Port: os.Getenv("TAGPROOF_SMTP_PORT"), User: os.Getenv("TAGPROOF_SMTP_USER"),
		Pass: os.Getenv("TAGPROOF_SMTP_PASSWORD"), From: os.Getenv("TAGPROOF_SMTP_FROM")}
	if to := os.Getenv("TAGPROOF_MAIL_URL"); to != "" {
		m.URL, m.Secret = to, os.Getenv("TAGPROOF_MAIL_SECRET")
		if u, err := url.Parse(to); err != nil || u.Scheme != "https" || u.Host == "" {
			return nil, errors.New("TAGPROOF_MAIL_URL must be an https address")
		}
		if len(m.Secret) < 16 {
			return nil, errors.New("TAGPROOF_MAIL_SECRET must be at least 16 characters: whoever has it can send mail in your name")
		}
		if m.Host != "" {
			return nil, errors.New("set TAGPROOF_MAIL_URL or TAGPROOF_SMTP_HOST, not both")
		}
		return m, nil
	}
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

// letter is what goes to the reader, whatever way it travels.
func (ev *Event) letter() (id, subject, body, page string) {
	text := plain(ev.Text) // *bold* and signs are for chats
	subject, _, _ = strings.Cut(text, "\n")
	subject, _, _ = strings.Cut(subject, " · http")
	if r := []rune(subject); len(r) > 150 {
		subject = string(r[:150]) + "…"
	}
	id = ev.DeliveryID // the same on every try: mail programs show a repeated message once
	if id == "" {
		b := make([]byte, 12)
		_, _ = rand.Read(b)
		id = hex.EncodeToString(b)
	}
	body = strings.ReplaceAll(text, "\n• ", "\n\n- ")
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
	if html, err := ev.html(); err == nil {
		page = string(html)
	}
	return id, subject, body, page
}

func (m *Mailer) message(to string, ev *Event, now time.Time) []byte {
	from, _ := mail.ParseAddress(m.From)
	id, subject, body, page := ev.letter()
	domain := from.Address[strings.LastIndexByte(from.Address, '@')+1:]

	var b bytes.Buffer
	parts := multipart.NewWriter(&b)
	for _, h := range [][2]string{
		{"From", from.String()}, {"To", to}, {"Subject", mime.QEncoding.Encode("utf-8", subject)},
		{"Date", now.Format(time.RFC1123Z)}, {"Message-ID", "<" + id + "@" + domain + ">"},
		{"Auto-Submitted", "auto-generated"}, {"MIME-Version", "1.0"},
		{"Content-Type", `multipart/alternative; boundary="` + parts.Boundary() + `"`},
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
	part := func(kind, s string) {
		w, _ := parts.CreatePart(textproto.MIMEHeader{"Content-Type": {kind + `; charset="utf-8"`}, "Content-Transfer-Encoding": {"quoted-printable"}})
		q := quotedprintable.NewWriter(w)
		_, _ = q.Write([]byte(strings.ReplaceAll(s, "\n", "\r\n")))
		_ = q.Close()
	}
	part("text/plain", body) // the last part is the one a mail program likes best
	if page != "" {
		part("text/html", page)
	}
	_ = parts.Close()
	return b.Bytes()
}

// Send delivers one alert to a list from ParseEmails. A password is never sent over a connection that is not encrypted.
func (m *Mailer) Send(ctx context.Context, to string, ev *Event) error {
	if m.URL != "" {
		return m.hand(ctx, to, ev)
	}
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

// hand gives the message to the web address. Only the answer "ok" counts: such an address may answer 200 with a page that
// says what went wrong.
func (m *Mailer) hand(ctx context.Context, to string, ev *Event) error {
	id, subject, text, page := ev.letter()
	data, _ := json.Marshal(map[string]string{"secret": m.Secret, "id": id, "to": to, "subject": subject, "text": text, "html": page})
	ctx, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.URL, bytes.NewReader(data))
	if err != nil {
		return errors.New("mail address not usable")
	}
	req.Header.Set("Content-Type", "application/json")
	c := http.Client{}
	if m.Client != nil {
		c = *m.Client
	}
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error { // Google answers with a redirect to the result
		if r.Method != http.MethodGet || r.URL.Scheme != "https" || len(via) > 5 {
			return errors.New("redirected with the message") // the secret stays with the address it was made for
		}
		return nil
	}
	resp, err := c.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("mail address not reached: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
	switch said := strings.TrimSpace(string(b)); {
	case resp.StatusCode == http.StatusOK && said == "ok":
		return nil
	case strings.HasPrefix(said, "error: "):
		return errors.New("mail not sent: " + firstLine(strings.TrimPrefix(said, "error: ")))
	default:
		return fmt.Errorf("mail not sent: the mail address answered %s without saying ok", resp.Status)
	}
}
