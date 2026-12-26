package store_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"tagproof/server/internal/store"
)

func TestOneConfirmationIsOneOrder(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, b := project(t, st, "a"), project(t, st, "b")

	// Many requests at once, with one key and with different ones: one scan.
	var wg sync.WaitGroup
	var mu sync.Mutex
	made := map[int64]int{}
	for i := range 20 {
		wg.Go(func() {
			sc, _, err := st.EnqueueOrder(ctx, a.ID, "manual", "", fmt.Sprintf("same-key-%d", i%4))
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			made[sc.ID]++
			mu.Unlock()
			if i == 7 {
				_, _ = st.Claim(ctx, "w") // the worker takes it in the middle
			}
		})
	}
	wg.Wait()
	if len(made) != 1 {
		t.Fatalf("scans: %v", made)
	}
	// The server stops: the scan is not tried again, and no old key opens a new one.
	_, _ = st.Claim(ctx, "w")
	if _, _, err := st.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		sc, created, err := st.EnqueueOrder(ctx, a.ID, "manual", "", fmt.Sprintf("same-key-%d", i))
		if err != nil || created || sc.Status != store.StatusError || !strings.Contains(sc.Message, "may have been placed already") {
			t.Fatalf("%+v %v %v", sc, created, err)
		}
	}
	if _, _, err := st.EnqueueOrder(ctx, b.ID, "manual", "", "same-key-1"); !errors.Is(err, store.ErrOrderUsed) {
		t.Fatal("a key of another project:", err)
	}
	if _, _, err := st.EnqueueOrder(ctx, a.ID, "manual", "", ""); !errors.Is(err, store.ErrOrderKey) {
		t.Fatal(err)
	}
	// A plain scan that is waiting gets the permission instead of a second scan.
	plain, _, _ := st.Enqueue(ctx, a.ID, "schedule", "")
	if sc, created, err := st.EnqueueOrder(ctx, a.ID, "manual", "", "another-key"); err != nil || created || sc.ID != plain.ID || !sc.AllowOrders {
		t.Fatalf("%+v %v %v", sc, created, err)
	}
}

// Projects the form made before journeys said that they place an order are marked when the server starts.
func TestOldOrderProjectsAreMarked(t *testing.T) {
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	const (
		journeys = "base_url: https://a.example\njourneys:\n  - name: Customer on a computer\n    devices:\n      - desktop-chrome\n    steps:\n      - goto: /\n  - name: Test order\n    devices:\n      - desktop-chrome\n    steps:\n      - goto: /\n"
		plan     = "name: a requirements\ndescription: Requirements chosen and approved by a person. Test orders were allowed by The owner.\n"
	)
	old := &store.Project{Name: "old", Journeys: journeys, Plan: plan}
	other := &store.Project{Name: "by hand", Journeys: journeys, Plan: "name: x\n"}
	for _, p := range []*store.Project{old, other} {
		if err := st.CreateProject(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	want := strings.Replace(journeys, "Test order\n", "Test order\n    places_order: true\n", 1)
	for range 2 { // and only once
		st.Close()
		if st, err = store.Open(file); err != nil {
			t.Fatal(err)
		}
	}
	defer st.Close()
	got, _ := st.GetProject(ctx, old.ID)
	if got.Journeys != want || !got.PlacesOrder() {
		t.Fatal(got.Journeys)
	}
	if o, _ := st.GetProject(ctx, other.ID); o.Journeys != journeys {
		t.Fatal("changed a file nobody but its owner knows") // the scanner leaves its order out
	}
	// An old version that comes back is marked too.
	to := *got
	to.Journeys, to.Plan = journeys, plan
	if err := st.ReplacePlan(ctx, got, &to, "restore"); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.GetProject(ctx, old.ID); got.Journeys != want {
		t.Fatal(got.Journeys)
	}
}
