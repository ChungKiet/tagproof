// Package pull loads orders from Shopify and purchases from GA4, one day after the other, and keeps them.
package pull

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Why a source did not give what it was asked for. The text is for people and never holds a key.
type Fault struct {
	Kind  string
	Text  string
	After time.Duration // Busy: when to come back
	Ended bool          // Refused: the app is no longer in the shop
}

func (f *Fault) Error() string { return f.Text }

const (
	Refused  = "refused"   // it does not accept the key: a person has to act
	NoAccess = "no_access" // the key is fine, but may not read this: a person has to act
	Busy     = "busy"      // its limits are used up
	Down     = "down"      // it cannot be reached, or fails
	Unusable = "unusable"  // it answered, but not with everything
	Gone     = "gone"      // it does not keep that day any more, nor any before it
)

// NeedsPerson says that trying again changes nothing.
func NeedsPerson(kind string) bool { return kind == Refused || kind == NoAccess }

func fault(kind, format string, a ...any) *Fault {
	return &Fault{Kind: kind, Text: fmt.Sprintf(format, a...)}
}

// tries is how often one request is sent when the other side fails, and throttled how often it waits for its turn.
const (
	tries     = 3
	throttled = 8
	maxAnswer = 64 << 20
)

type web struct {
	http  *http.Client
	sleep func(context.Context, time.Duration) error
}

func newWeb(sleep func(context.Context, time.Duration) error) web {
	if sleep == nil {
		sleep = func(ctx context.Context, d time.Duration) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d):
				return nil
			}
		}
	}
	return web{sleep: sleep, http: &http.Client{
		Timeout: 90 * time.Second,
		// The requests carry keys. They go to the addresses written in this package and nowhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type answer struct {
	status int
	header http.Header
	body   []byte
}

func (w web) post(ctx context.Context, who, url, kind string, body []byte, header map[string]string) (answer, error) {
	return w.send(ctx, http.MethodPost, who, url, kind, body, header)
}

// send asks once, and again while the other side fails.
func (w web) send(ctx context.Context, method, who, url, kind string, body []byte, header map[string]string) (answer, error) {
	var last *Fault
	for try := range tries {
		if try > 0 {
			if err := w.sleep(ctx, time.Duration(try*try)*2*time.Second); err != nil {
				return answer{}, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
		if err != nil {
			return answer{}, err
		}
		if kind != "" {
			req.Header.Set("Content-Type", kind)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "tagproof-server")
		for k, v := range header {
			req.Header.Set(k, v)
		}
		resp, err := w.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return answer{}, ctx.Err()
			}
			last = fault(Down, "%s cannot be reached.", who)
			continue
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
		resp.Body.Close()
		switch {
		case ctx.Err() != nil:
			return answer{}, ctx.Err()
		case err != nil:
			last = fault(Down, "%s broke off its answer.", who)
		case len(b) > maxAnswer:
			return answer{}, fault(Unusable, "%s gave an answer that is too large.", who)
		case resp.StatusCode >= 500:
			last = fault(Down, "%s answers with an error of its own (HTTP %d).", who, resp.StatusCode)
		default:
			return answer{resp.StatusCode, resp.Header, b}, nil
		}
	}
	return answer{}, last
}

func retryAfter(h http.Header, otherwise time.Duration) time.Duration {
	if n, err := strconv.ParseFloat(h.Get("Retry-After"), 64); err == nil && n >= 0 && n < 86400 {
		return time.Duration(n * float64(time.Second))
	}
	return otherwise
}

var (
	reMail  = regexp.MustCompile(`[^\s"\\<>(),:;]+@[^\s"\\<>(),:;]+`)
	reSpace = regexp.MustCompile(`\s+`)
)

// said shortens what the other side wrote, for a message.
func said(s string) string {
	s = strings.TrimSpace(reSpace.ReplaceAllString(reMail.ReplaceAllString(s, "(email)"), " "))
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

// clean takes email addresses out of an answer: a shop that sends one as the number of an order is not our affair.
func clean(page []byte) []byte { return reMail.ReplaceAll(page, []byte("(email)")) }

func kindOf(err error) (*Fault, bool) {
	var f *Fault
	ok := errors.As(err, &f)
	return f, ok
}
