package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestAuditQueue(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	pub, err := st.EnqueuePublicAudit(ctx, "https://visitor.example/", "", 2, "", 0)
	if err != nil || !pub.Public || len(pub.ShareToken) < 32 {
		t.Fatalf("public audit: %+v %v", pub, err)
	}
	own, created, err := st.EnqueueAudit(ctx, "https://mine.example/")
	if err != nil || !created || own.ShareToken != "" {
		t.Fatalf("own audit: %+v %v %v", own, created, err)
	}
	if again, created, _ := st.EnqueueAudit(ctx, "https://mine.example/"); created || again.ID != own.ID {
		t.Fatal("the same waiting address must not be queued twice")
	}
	// Another visitor's private link must never be handed out.
	if a, created, _ := st.EnqueueAudit(ctx, "https://visitor.example/"); !created || a.ID == pub.ID {
		t.Fatal("a public audit was reused")
	}
	if _, err := st.EnqueuePublicAudit(ctx, "https://b.example/", "", 2, "", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnqueuePublicAudit(ctx, "https://c.example/", "", 2, "", 0); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("third public audit: %v", err)
	}
	if n, _ := st.AuditsAhead(ctx, pub); n != 2 {
		t.Fatalf("ahead of the visitor: %d, want the 2 of the owner", n)
	}

	a, err := st.ClaimAudit(ctx)
	if err != nil || a.ID != own.ID || a.Status != AuditRunning {
		t.Fatalf("the owner's audit goes first: %+v %v", a, err)
	}
	if _, err := st.DeleteAudit(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("a running audit must not be deleted")
	}
	if err := st.AuditProgress(ctx, a.ID, 40, "Checked 3 pages"); err != nil {
		t.Fatal(err)
	}
	if err := st.CompleteAudit(ctx, a.ID, 2, 1, []AuditArea{{Area: "consent", Status: "fail", Note: "n"}}, "dir"); err != nil {
		t.Fatal(err)
	}
	// Progress that arrives late does not reopen it.
	_ = st.AuditProgress(ctx, a.ID, 41, "late")
	got, err := st.GetAudit(ctx, a.ID)
	if err != nil || !got.Done() || got.Progress != 100 || got.Stage != "" || got.Errors != 2 || len(got.Areas) != 1 || got.FinishedAt == nil {
		t.Fatalf("completed: %+v %v", got, err)
	}
	if d := time.Since(got.QueuedAt); d < 0 || d > time.Minute {
		t.Fatalf("queued_at is off by %s", d)
	}
}

func TestAuditShareAndRecover(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, _, _ := st.EnqueueAudit(ctx, "https://x.example/")
	until := time.Now().Add(time.Hour)
	shared, err := st.ShareAudit(ctx, a.ID, &until)
	if err != nil {
		t.Fatal(err)
	}
	token := shared.ShareToken
	if got, err := st.AuditByShareToken(ctx, token); err != nil || got.ID != a.ID {
		t.Fatal("share link does not work")
	}
	if _, err := st.ShareAudit(ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{token, ""} {
		if _, err := st.AuditByShareToken(ctx, tok); !errors.Is(err, ErrNotFound) {
			t.Fatalf("token %q still opens a report", tok)
		}
	}
	// The server stops during the audit: it runs again, but only once.
	for _, want := range []string{AuditQueued, AuditError} {
		if c, err := st.ClaimAudit(ctx); err != nil || c.ID != a.ID {
			t.Fatal(c, err)
		}
		if n, err := st.RecoverInterruptedAudits(ctx); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		if got, _ := st.GetAudit(ctx, a.ID); got.Status != want || (got.Message == "") != (want == AuditQueued) || (got.FinishedAt == nil) != (want == AuditQueued) {
			t.Fatalf("recovered: %+v", got)
		}
	}

	if v, err := st.Setting(ctx, "k"); v != "" || err != nil {
		t.Fatal(v, err)
	}
	_ = st.SetSetting(ctx, "k", "1")
	_ = st.SetSetting(ctx, "k", "2")
	if v, _ := st.Setting(ctx, "k"); v != "2" {
		t.Fatal(v)
	}
}
