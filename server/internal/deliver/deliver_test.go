package deliver_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/deliver"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

// box is a set of recipients, some of which refuse.
type box struct {
	mu   sync.Mutex
	bad  map[string]error
	got  map[string][]alert.Event // accepted
	seen map[string][]alert.Event // tried
	hang map[string]chan struct{}
}

func newBox() *box {
	return &box{bad: map[string]error{}, got: map[string][]alert.Event{}, seen: map[string][]alert.Event{}, hang: map[string]chan struct{}{}}
}

func (b *box) Send(ctx context.Context, to string, ev *alert.Event) error {
	b.mu.Lock()
	b.seen[to] = append(b.seen[to], *ev)
	err, hang := b.bad[to], b.hang[to]
	b.mu.Unlock()
	if hang != nil {
		select {
		case <-hang:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.got[to] = append(b.got[to], *ev)
	return nil
}

func (b *box) count(to string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.got[to])
}

const hook, ann, bob = "https://hooks.example.com/SECRET", "mailto:ann@x.com", "mailto:bob@x.com"

type world struct {
	t   *testing.T
	st  *store.Store
	p   *store.Project
	box *box
	now time.Time
	run *deliver.Runner
}

func start(t *testing.T) *world {
	w := &world{t: t, st: testutil.OpenStore(t), box: newBox(), now: time.Now()}
	w.p = &store.Project{Name: "shop", Journeys: "j", Plan: "p", WebhookURL: hook, AlertEmail: "ann@x.com, bob@x.com"}
	if err := w.st.CreateProject(context.Background(), w.p); err != nil {
		t.Fatal(err)
	}
	w.run = &deliver.Runner{Store: w.st, Notifier: w.box, Log: slog.New(slog.DiscardHandler), Now: func() time.Time { return w.now }}
	return w
}

// tell queues the message of a made-up scan.
func (w *world) tell(id int64, text string) {
	w.t.Helper()
	if err := w.st.Tell(context.Background(), store.FromScan, id, w.p.ID, "new_errors", &alert.Event{Kind: "new_errors", Text: text}, w.p.AlertTargets()); err != nil {
		w.t.Fatal(err)
	}
	w.now = w.now.Add(time.Second)
}

func (w *world) deliver() (n int) {
	w.t.Helper()
	for {
		ok, err := w.run.RunNext(context.Background())
		if err != nil {
			w.t.Fatal(err)
		}
		if !ok {
			return n
		}
		n++
	}
}

func (w *world) of(target string) (out []store.Delivery) {
	list, err := w.st.Deliveries(context.Background(), w.p.ID, 100)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, d := range list {
		if d.Target == target {
			out = append(out, d)
		}
	}
	return out
}

func TestOneThatFailsStopsNobodyElse(t *testing.T) {
	w := start(t)
	w.box.bad[ann] = errors.New("mail server refused ann@x.com: 550 no such user")
	w.tell(1, "broken")
	w.tell(1, "broken") // the same scan again, after a crash
	if n := w.deliver(); n != 3 {
		t.Fatalf("%d sends", n)
	}
	if w.box.count(hook) != 1 || w.box.count(bob) != 1 || w.box.count(ann) != 0 {
		t.Fatal(w.box.got)
	}
	d := w.of(ann)[0]
	if d.State != store.DeliveryQueued || d.Attempts != 1 || !strings.Contains(d.Error, "550") || d.NextAt == nil {
		t.Fatalf("%+v", d)
	}

	// Every wait passes, and nothing is tried in between.
	for i, wait := range deliver.Waits {
		w.now = w.now.Add(wait - time.Second)
		if n := w.deliver(); n != 0 {
			t.Fatalf("wait %d: tried too early", i)
		}
		w.now = w.now.Add(2 * time.Second)
		if n := w.deliver(); n != 1 {
			t.Fatalf("wait %d: %d tries", i, n)
		}
	}
	d = w.of(ann)[0]
	if d.State != store.DeliveryFailed || d.Attempts != len(deliver.Waits)+1 || d.EndAt == nil || d.NextAt != nil {
		t.Fatalf("%+v", d)
	}
	w.now = w.now.Add(1000 * time.Hour)
	if n := w.deliver(); n != 0 {
		t.Fatal("tried for ever")
	}
	if len(w.box.seen[hook]) != 1 || len(w.box.seen[bob]) != 1 {
		t.Fatal("the others got it more than once")
	}
	ids := map[string]bool{}
	for _, ev := range w.box.seen[ann] {
		ids[ev.DeliveryID] = true
	}
	if len(ids) != 1 || ids[""] {
		t.Fatalf("a repeated message must carry one id: %v", ids)
	}

	// By hand: once, and only what was given up.
	delete(w.box.bad, ann)
	ctx := context.Background()
	if err := w.st.Resend(ctx, w.p.ID, d.ID); err != nil {
		t.Fatal(err)
	}
	if err := w.st.Resend(ctx, w.p.ID, d.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("pressed twice:", err)
	}
	if w.deliver(); w.box.count(ann) != 1 {
		t.Fatal("not sent again")
	}
	if text := w.box.got[ann][0].Text; !strings.Contains(text, "broken\n(Written on ") || !strings.Contains(text, "could not be delivered earlier") {
		t.Fatalf("a late message does not say so: %q", text)
	}
	if strings.Contains(w.box.got[bob][0].Text, "Written on") {
		t.Fatal("one in time says it is late")
	}
	if d = w.of(ann)[0]; d.State != store.DeliverySent || d.Error != "" {
		t.Fatalf("%+v", d)
	}
	if err := w.st.Resend(ctx, w.p.ID, d.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("an accepted message was sent again:", err)
	}
}

func TestMessagesKeepTheirOrder(t *testing.T) {
	w := start(t)
	w.box.bad[hook] = errors.New("webhook answered 503")
	w.tell(1, "broken")
	w.deliver()
	delete(w.box.bad, hook)
	w.tell(2, "fixed") // a reason to try at once, not after the wait
	w.deliver()
	var texts []string
	for _, ev := range w.box.got[hook] {
		texts = append(texts, ev.Text)
	}
	if !slices.Equal(texts, []string{"broken", "fixed"}) {
		t.Fatal(texts)
	}
}

func TestARecipientThatWasTakenOff(t *testing.T) {
	w := start(t)
	w.tell(1, "broken")
	if err := w.st.SetAlerts(context.Background(), w.p.ID, "", "bob@x.com"); err != nil {
		t.Fatal(err)
	}
	w.deliver()
	if w.box.count(hook)+w.box.count(ann) != 0 || w.box.count(bob) != 1 || w.of(ann)[0].State != store.DeliveryDropped {
		t.Fatal(w.box.got, w.of(ann))
	}
	w.tell(2, "again")
	if err := w.st.DeleteProject(context.Background(), w.p.ID, false); err != nil {
		t.Fatal(err)
	}
	if n := w.deliver(); n != 0 {
		t.Fatal("a deleted project still sends")
	}
}

// The server stops while a message is on its way: it is tried again, by whoever starts next, with the same id.
func TestAStopLosesNothing(t *testing.T) {
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "tagproof.db")
	st, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	p := &store.Project{Name: "shop", Journeys: "j", Plan: "p", WebhookURL: hook}
	if err := st.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := st.Tell(ctx, store.FromScan, 1, p.ID, "new_errors", &alert.Event{Text: "broken"}, p.AlertTargets()); err != nil {
		t.Fatal(err)
	}
	first, err := st.ClaimDelivery(ctx, time.Now().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	st.Close() // killed: nothing was written down

	if st, err = store.Open(file); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if n, err := st.RecoverDeliveries(ctx); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	b := newBox()
	r := &deliver.Runner{Store: st, Notifier: b, Log: slog.New(slog.DiscardHandler), Now: func() time.Time { return time.Now().Add(time.Second) }}
	if ok, err := r.RunNext(ctx); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if len(b.got[hook]) != 1 || b.got[hook][0].DeliveryID != first.Token {
		t.Fatalf("%+v", b.got)
	}
}

// With several loops, one recipient that never answers does not hold up the others, and nothing is sent twice.
func TestOneThatHangs(t *testing.T) {
	w := start(t)
	release := make(chan struct{})
	w.box.hang[hook] = release
	for i := range int64(5) {
		w.tell(i+1, fmt.Sprint("message ", i+1))
	}
	ctx, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for range 4 {
		r := &deliver.Runner{Store: w.st, Notifier: w.box, Log: slog.New(slog.DiscardHandler), Poll: 5 * time.Millisecond, Now: func() time.Time { return time.Now().Add(time.Second) }}
		wg.Go(func() { r.Loop(ctx) })
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("never: " + what)
			}
		}
	}
	until("the others get theirs", func() bool { return w.box.count(ann) == 5 && w.box.count(bob) == 5 })
	if w.box.count(hook) != 0 {
		t.Fatal("it did not hang")
	}
	close(release)
	until("the slow one gets its own", func() bool { return w.box.count(hook) == 5 })
	stop()
	wg.Wait()
	for _, to := range []string{hook, ann, bob} {
		for i, ev := range w.box.got[to] {
			if ev.Text != fmt.Sprint("message ", i+1) {
				t.Fatalf("%s got %q as number %d", to, ev.Text, i+1)
			}
		}
	}
}

// A real receiver that answers 500 first: the message is the same, and the stored error does not hold the address.
func TestAgainOverHTTP(t *testing.T) {
	var bodies []alert.Event
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var ev alert.Event
		_ = json.NewDecoder(r.Body).Decode(&ev)
		if bodies = append(bodies, ev); len(bodies) == 1 {
			rw.WriteHeader(500)
		}
	}))
	defer srv.Close()
	w := start(t)
	w.p.WebhookURL, w.p.AlertEmail = srv.URL+"/SECRET", ""
	if err := w.st.SetAlerts(context.Background(), w.p.ID, w.p.WebhookURL, ""); err != nil {
		t.Fatal(err)
	}
	w.run.Notifier = alert.Sender{}
	w.tell(1, "broken")
	w.deliver()
	if d := w.of(w.p.WebhookURL)[0]; d.State != store.DeliveryQueued || d.Error != "webhook answered 500 Internal Server Error" {
		t.Fatalf("%+v", d)
	}
	w.now = w.now.Add(deliver.Waits[0] + time.Second)
	w.deliver()
	if len(bodies) != 2 || bodies[0].Text != bodies[1].Text || bodies[0].DeliveryID == "" || bodies[0].DeliveryID != bodies[1].DeliveryID {
		t.Fatalf("%+v", bodies)
	}
	srv.Close()
	w.tell(2, "again")
	w.deliver()
	if d := w.of(w.p.WebhookURL)[0]; d.State != store.DeliveryQueued || strings.Contains(d.Error, "SECRET") || !strings.Contains(d.Error, "not reached") {
		t.Fatalf("%+v", d)
	}
}
