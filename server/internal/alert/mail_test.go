package alert_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/testutil"
)

func TestParseEmails(t *testing.T) {
	for in, want := range map[string]string{"": "", " a@x.com ": "a@x.com", "a@x.com,b.c+d@y.co.uk": "a@x.com, b.c+d@y.co.uk", "a@x.com,,": "a@x.com"} {
		if got, err := alert.ParseEmails(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"a", "a@", "@x.com", "a@x", "A <a@x.com>", "a@x.com\r\nBcc: b@y.com", "a@x.com b@y.com", `"a b"@x.com`, "<a@x.com>", "a@[127.0.0.1]",
		"a@x.com,b@x.com,c@x.com,d@x.com,e@x.com,f@x.com"} {
		if got, err := alert.ParseEmails(bad); err == nil {
			t.Errorf("%q accepted: %q", bad, got)
		}
	}
}

func TestEmailAlert(t *testing.T) {
	srv := testutil.NewSMTP(t, true)
	m := &alert.Mailer{Host: srv.Host, Port: srv.Port, User: "me", Pass: "pw", From: "TagProof <alerts@example.com>", TLS: srv.Trust}
	ev := &alert.Event{DeliveryID: "same-on-every-try", StopURL: "https://tp.example.com/stop/s3cret", Project: "shop\r\nBcc: x@evil.com", ReportURL: "https://tp.example.com/scans/7",
		Text: "❌ *shop\r\nBcc: x@evil.com*: 1 new tracking error in scan #7 · https://tp.example.com/scans/7\nFirst scan after: GTM-X version 2\n• GA4 \"purchase\" was sent 2 times.\n.\nend"}
	s := alert.Sender{Mail: m}
	if err := s.Send(context.Background(), alert.MailTarget("a@x.com, b@y.com"), ev); err != nil {
		t.Fatal(err)
	}
	got := srv.Got()
	if len(got) != 1 || !got[0].Encrypted || got[0].Auth == "" || len(got[0].To) != 2 || !strings.Contains(got[0].From, "<alerts@example.com>") {
		t.Fatalf("%+v", got)
	}
	msg, err := mail.ReadMessage(strings.NewReader(got[0].Data))
	if err != nil {
		t.Fatal(err)
	}
	if msg.Header.Get("Bcc") != "" || msg.Header.Get("Date") == "" || msg.Header.Get("Message-Id") == "" || msg.Header.Get("To") != "a@x.com, b@y.com" {
		t.Fatalf("headers: %v", msg.Header)
	}
	if h := msg.Header; h.Get("Message-Id") != "<same-on-every-try@example.com>" || h.Get("List-Unsubscribe") != "<https://tp.example.com/stop/s3cret>" || h.Get("List-Unsubscribe-Post") != "List-Unsubscribe=One-Click" {
		t.Fatalf("headers: %v", h)
	}
	if b, _ := json.Marshal(ev); strings.Contains(string(b), "s3cret") {
		t.Fatal("a webhook gets the link of a reader")
	}
	if sub, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject")); !strings.HasPrefix(sub, "❌ shop") || strings.Contains(sub, "http") {
		t.Fatalf("subject: %q", sub)
	}
	b, _ := io.ReadAll(quotedprintable.NewReader(msg.Body))
	for _, w := range []string{"First scan after: GTM-X version 2", "- GA4 \"purchase\" was sent 2 times.", "https://tp.example.com/scans/7", "asks for a sign-in", "To stop these messages: https://tp.example.com/stop/s3cret"} {
		if !strings.Contains(string(b), w) {
			t.Errorf("body lacks %q:\n%s", w, b)
		}
	}

	srv.Refuse = "gone@x.com"
	if err := s.Send(context.Background(), alert.MailTarget("gone@x.com"), ev); err == nil || !strings.Contains(err.Error(), "gone@x.com") {
		t.Fatal(err)
	}
	m.TLS = nil // the certificate is not trusted: nothing may be sent
	if err := s.Send(context.Background(), alert.MailTarget("a@x.com"), ev); err == nil || len(srv.Got()) != 1 {
		t.Fatal("sent over a connection that is not trusted:", err)
	}
	if err := (alert.Sender{}).Send(context.Background(), alert.MailTarget("a@x.com"), ev); !errors.Is(err, alert.ErrNoMail) {
		t.Fatal(err)
	}
}

func TestWebhookErrorHidesTheAddress(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	err := alert.Sender{}.Send(context.Background(), srv.URL+"/services/SECRET", &alert.Event{})
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatal(err)
	}
}

func TestMailerFromEnv(t *testing.T) {
	t.Setenv("TAGPROOF_SMTP_HOST", "")
	if m, err := alert.MailerFromEnv(); m != nil || err != nil {
		t.Fatal(m, err)
	}
	t.Setenv("TAGPROOF_SMTP_HOST", "smtp.example.com")
	if _, err := alert.MailerFromEnv(); err == nil {
		t.Fatal("no sender address")
	}
	t.Setenv("TAGPROOF_SMTP_USER", "a@example.com")
	if m, err := alert.MailerFromEnv(); err != nil || m.Port != "587" || m.From != "a@example.com" {
		t.Fatal(m, err)
	}
}
