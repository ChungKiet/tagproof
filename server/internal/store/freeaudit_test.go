package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestFreeAuditQuota(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "free.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	enqueue := func(form string, at time.Time, limit int) (*Audit, error) {
		return s.EnqueueFreeAudit(ctx, "https://shop.example", "", limit, form, 0, "network", at)
	}
	if _, err := enqueue("busy", now, 0); !errors.Is(err, ErrQueueFull) {
		t.Fatal(err)
	}
	a, err := enqueue("first", now, 10)
	if err != nil {
		t.Fatal(err)
	}
	b, err := enqueue("first", now, 10)
	if err != nil || a.ID != b.ID {
		t.Fatal("duplicate")
	}
	later := now.Add(48 * time.Hour)
	if _, err := s.ShareAudit(ctx, a.ID, &later); err == nil {
		t.Fatal("free report extended")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	results := make(chan error, 8)
	for i := range 8 {
		go func() { _, err := enqueue(fmt.Sprint(i), now, 15); results <- err }()
	}
	count := 0
	for range 8 {
		if err := <-results; err == nil {
			count++
		} else if !errors.Is(err, ErrFreeAuditLimit) {
			t.Fatal(err)
		}
	}
	if count != 1 {
		t.Fatal("quota", count)
	}
	if _, err := enqueue("later", now.Add(24*time.Hour), 15); err != nil {
		t.Fatal(err)
	}
	expired, err := s.EnqueueFreeAudit(ctx, "https://old.example", "", 15, "old", 0, "other", now.Add(-25*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuditByShareToken(ctx, expired.ShareToken); !errors.Is(err, ErrLinkEnded) {
		t.Fatal(err)
	}
}
