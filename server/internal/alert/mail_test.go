package alert_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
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
	if sub, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject")); !strings.HasPrefix(sub, "shop") || strings.Contains(sub, "http") {
		t.Fatalf("subject: %q", sub)
	}
	kind, par, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if kind != "multipart/alternative" {
		t.Fatal(kind)
	}
	parts := multipart.NewReader(msg.Body, par["boundary"])
	read := func(want string) string { // NextPart decodes quoted-printable
		p, err := parts.NextPart()
		if err != nil || !strings.HasPrefix(p.Header.Get("Content-Type"), want) {
			t.Fatal(want, err)
		}
		b, _ := io.ReadAll(p)
		return string(b)
	}
	b, page := read("text/plain"), read("text/html")
	for _, w := range []string{"First scan after: GTM-X version 2", "- GA4 \"purchase\" was sent 2 times.", "https://tp.example.com/scans/7", "asks for a sign-in", "To stop these messages: https://tp.example.com/stop/s3cret"} {
		if !strings.Contains(b, w) {
			t.Errorf("body lacks %q:\n%s", w, b)
		}
	}
	for _, w := range []string{"First scan after: GTM-X version 2", "GA4 &#34;purchase&#34; was sent 2 times.", `href="https://tp.example.com/scans/7"`, "asks for a sign-in", `href="https://tp.example.com/stop/s3cret"`} {
		if !strings.Contains(page, w) {
			t.Errorf("page lacks %q:\n%s", w, page)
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

func TestMailThroughAWebAddress(t *testing.T) {
	var got map[string]string
	say, posts := "ok", 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /send", func(w http.ResponseWriter, r *http.Request) {
		posts++
		_ = json.NewDecoder(r.Body).Decode(&got)
		http.Redirect(w, r, "/said", http.StatusFound)
	})
	mux.HandleFunc("GET /said", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, say) })
	mux.HandleFunc("POST /away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/send", http.StatusTemporaryRedirect)
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	m := &alert.Mailer{URL: srv.URL + "/send", Secret: "a secret of this server", Client: srv.Client()}
	s := alert.Sender{Mail: m}
	ev := &alert.Event{Kind: "account", DeliveryID: "one", Letter: &alert.Letter{Title: "Finish <your> account", Button: "Go", URL: "https://tp.example.com/signup/x", Foot: "Why"}}
	ev.Text, ev.Foot = ev.Letter.Text(), ev.Letter.Foot
	if err := s.Send(context.Background(), alert.MailTarget("a@x.com"), ev); err != nil {
		t.Fatal(err)
	}
	if got["secret"] != m.Secret || got["id"] != "one" || got["to"] != "a@x.com" || got["subject"] != "Finish <your> account" ||
		!strings.Contains(got["text"], "https://tp.example.com/signup/x") || !strings.Contains(got["html"], "Finish &lt;your&gt; account") {
		t.Fatalf("%v", got)
	}
	say = "error: Service invoked too many times for one day"
	if err := s.Send(context.Background(), alert.MailTarget("a@x.com"), ev); err == nil || !strings.Contains(err.Error(), "too many times") {
		t.Fatal(err)
	}
	say = "<!doctype html><title>Sign in</title>" // 200, and nothing was sent
	if err := s.Send(context.Background(), alert.MailTarget("a@x.com"), ev); err == nil {
		t.Fatal("a page counts as sent")
	}
	m.URL, posts = srv.URL+"/away", 0
	if err := s.Send(context.Background(), alert.MailTarget("a@x.com"), ev); err == nil || posts != 0 || strings.Contains(err.Error(), srv.URL) {
		t.Fatal("the secret went on to another address:", err)
	}
}

func TestMailAddressFromEnv(t *testing.T) {
	t.Setenv("TAGPROOF_SMTP_HOST", "")
	for _, c := range []struct {
		url, secret, host string
		ok                bool
	}{{"https://x.example/s", "0123456789abcdef", "", true}, {"http://x.example/s", "0123456789abcdef", "", false}, {"https://x.example/s", "short", "", false}, {"https://x.example/s", "0123456789abcdef", "smtp.example.com", false}} {
		t.Setenv("TAGPROOF_MAIL_URL", c.url)
		t.Setenv("TAGPROOF_MAIL_SECRET", c.secret)
		t.Setenv("TAGPROOF_SMTP_HOST", c.host)
		if m, err := alert.MailerFromEnv(); (err == nil && m != nil) != c.ok {
			t.Errorf("%+v: %v %v", c, m, err)
		}
	}
}
