// Package deliver sends the messages that wait in the store, and tries again when a recipient cannot be reached.
package deliver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/store"
)

// Waits is the time after each failed try. After the last one a message is given up and waits for a person.
var Waits = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}

const (
	sendTimeout = 40 * time.Second
	// grace is what a message that is on its way still gets when the server stops.
	grace = 5 * time.Second
	// late: from here on a message says when it was written.
	late = 10 * time.Minute
)

type Notifier interface {
	Send(ctx context.Context, target string, ev *alert.Event) error
}

type Runner struct {
	Store    *store.Store
	Notifier Notifier
	Log      *slog.Logger
	// PublicURL is where the readers of an email find the page that ends them.
	PublicURL string
	Poll      time.Duration    // how often to look for messages that are due, default 1s
	Now       func() time.Time // nil: time.Now
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// RunNext sends one message that is due. It returns false when there was none.
func (r *Runner) RunNext(ctx context.Context) (bool, error) {
	d, err := r.Store.ClaimDelivery(ctx, r.now())
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// What happened to it is written down even when the server is asked to stop meanwhile.
	keep := context.WithoutCancel(ctx)
	p, err := r.Store.GetProject(keep, d.ProjectID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return true, nil // deleted, and the message with it
		}
		return true, errors.Join(err, r.Store.RetryDelivery(keep, d.ID, "internal error", r.now().Add(Waits[0])))
	}
	if !slices.Contains(p.AlertTargets(), d.Target) {
		why := "no longer a recipient of this project"
		if to, ok := strings.CutPrefix(d.Target, "mailto:"); ok && p.StoppedBy(to) {
			why = "stopped by the recipient"
		}
		return true, r.Store.EndDelivery(keep, d.ID, store.DeliveryDropped, why)
	}
	var ev alert.Event
	if err := json.Unmarshal(d.Body, &ev); err != nil {
		return true, errors.Join(err, r.Store.EndDelivery(keep, d.ID, store.DeliveryFailed, "the stored message cannot be read"))
	}
	ev.DeliveryID = d.Token
	if to, ok := strings.CutPrefix(d.Target, "mailto:"); ok && r.PublicURL != "" {
		if token, err := r.Store.StopLink(keep, p.ID, to); err != nil {
			r.Log.Error("no link to stop the messages", "project", p.Name, "err", err)
		} else {
			ev.StopURL = r.PublicURL + "/stop/" + token
		}
	}
	if r.now().Sub(d.CreatedAt) > late {
		ev.Text += "\n(Written on " + d.CreatedAt.Format("2 Jan 2006, 15:04 UTC") + "; it could not be delivered earlier.)"
	}
	if err := r.send(ctx, d.Target, &ev); err != nil {
		why := short(err.Error())
		log := r.Log.With("project", p.Name, "message", d.ID, "try", d.Attempts, "err", why)
		// A test that arrives hours later is no use: whoever asked for it wants to know now.
		if d.Attempts > len(Waits) || d.Kind == store.FromTest {
			log.Error("alert given up")
			return true, r.Store.EndDelivery(keep, d.ID, store.DeliveryFailed, why)
		}
		next := r.now().Add(Waits[d.Attempts-1])
		log.Warn("alert not delivered", "again", next.Format(time.RFC3339))
		return true, r.Store.RetryDelivery(keep, d.ID, why, next)
	}
	return true, r.Store.EndDelivery(keep, d.ID, store.DeliverySent, "")
}

func (r *Runner) send(ctx context.Context, target string, ev *alert.Event) (err error) {
	to, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
	defer cancel()
	defer context.AfterFunc(ctx, func() {
		select {
		case <-to.Done():
		case <-time.After(grace):
			cancel()
		}
	})()
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("internal error: %v", p)
		}
	}()
	return r.Notifier.Send(to, target, ev)
}

func short(s string) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

// Loop sends until ctx is cancelled. Several may run: a recipient that hangs then holds up only its own messages.
func (r *Runner) Loop(ctx context.Context) {
	poll := r.Poll
	if poll == 0 {
		poll = time.Second
	}
	for ctx.Err() == nil {
		worked, err := r.RunNext(ctx)
		if err != nil && ctx.Err() == nil {
			r.Log.Error("deliver", "err", err)
		}
		if worked && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(poll):
		}
	}
}
