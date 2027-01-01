package store_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

func TestFiveAuditsWithin24Hours(t *testing.T) {
	st, ctx := testutil.OpenStore(t), context.Background()
	_, ws, err := st.SignUp(ctx, "ann@ann.example", "hash", "ann")
	if err != nil {
		t.Fatal(err)
	}
	in := store.In(ctx, ws.ID)
	ws.MaxWaiting = 0
	if err := st.SaveWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	left := func(at time.Time) store.Allowance {
		t.Helper()
		a, err := st.Allowance(ctx, ws.ID, at)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	var ids []int64
	start := func(n int) error {
		a, created, err := st.EnqueueAudit(in, fmt.Sprintf("https://%d.example", n))
		if err == nil && created {
			ids = append(ids, a.ID)
		}
		return err
	}
	for n := range 5 {
		if err := start(n); err != nil {
			t.Fatal(n, err)
		}
	}
	var full *store.ErrDayFull
	if err := start(5); !errors.As(err, &full) || full.Max != 5 || time.Until(full.Next) < 23*time.Hour {
		t.Fatal("a sixth one:", err)
	}
	if err := start(4); err != nil { // asked again for one that waits: no new audit
		t.Error(err)
	}
	// One that failed gives its place back. One that was deleted does not.
	if err := st.FailAudit(ctx, ids[0], "the server broke", ""); err != nil {
		t.Fatal(err)
	}
	if a := left(time.Now()); a.Left != 1 {
		t.Errorf("after one that failed: %+v", a)
	}
	if _, err := st.DeleteAudit(in, ids[1]); err != nil {
		t.Fatal(err)
	}
	if a := left(time.Now()); a.Left != 1 {
		t.Errorf("after one that was deleted: %+v", a)
	}
	if err := start(6); err != nil {
		t.Error(err)
	}
	if a := left(time.Now().Add(25 * time.Hour)); a.Left != 5 {
		t.Errorf("a day later: %+v", a)
	}
	// The workspace of the operator has no limit.
	for n := range 8 {
		if _, _, err := st.EnqueueAudit(ctx, fmt.Sprintf("https://%d.own.example", n)); err != nil {
			t.Fatal(err)
		}
	}
}
