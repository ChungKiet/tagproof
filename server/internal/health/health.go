// Package health says how the server itself is doing: how many scans, audits and reconciliations came to a result, how
// long they waited and ran, what they took, what is stuck, and what a person can do about it. What the scans found on the
// websites is kept apart: a server that finds many errors is a healthy one.
package health

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"tagproof/server/internal/store"
)

// Limits is what the server was started with.
type Limits struct {
	Workers, AuditWorkers int
	Scan, Audit           time.Duration // the longest a run may take
}

const (
	auditDefault = 8 * time.Minute
	scanDefault  = 15 * time.Minute
	reconLimit   = 30 * time.Minute
	// slack is what a run gets on top: for closing its browsers and storing the result.
	slack = 3 * time.Minute

	longWait = 15 * time.Minute
	noWorker = 2 * time.Minute // waiting this long while nothing runs means that nobody works
	lowDisk  = 2 << 30
	enough   = 20 // with fewer runs, a p95 is only the slowest one
)

// Of says when a run of each kind is stuck.
func (l Limits) Of() map[string]time.Duration {
	scan, audit := l.Scan, l.Audit
	if scan == 0 {
		scan = scanDefault
	}
	if audit == 0 {
		audit = auditDefault
	}
	return map[string]time.Duration{store.RunScan: scan + slack, store.RunAudit: audit + slack, store.RunRecon: reconLimit}
}

// Spread is the middle and the slow end of some times, in seconds.
type Spread struct {
	N      int     `json:"n"`
	Median float64 `json:"median_seconds"`
	P95    float64 `json:"p95_seconds"`
	Max    float64 `json:"max_seconds"`
}

// Few says that there are too few runs for a p95: it is the slowest of them.
func (s Spread) Few() bool { return s.N < enough }

func spread(list []time.Duration) Spread {
	if len(list) == 0 {
		return Spread{}
	}
	slices.Sort(list)
	at := func(q int) float64 { return list[(len(list)*q+99)/100-1].Seconds() } // nearest rank
	return Spread{N: len(list), Median: at(50), P95: at(95), Max: list[len(list)-1].Seconds()}
}

// Kind is what is known about the scans, the audits or the reconciliations of the period.
type Kind struct {
	Kind      string         `json:"kind"`
	Done      int            `json:"done"`
	Failed    int            `json:"failed"`
	Cancelled int            `json:"cancelled"`
	Ends      map[string]int `json:"ends"` // by cause
	Wait      Spread         `json:"wait"` // from when it could start until it did
	Took      Spread         `json:"took"` // of the ones with a result
	CPU       Spread         `json:"cpu"`
	Memory    int64          `json:"memory_max_bytes"` // the most one of them held
}

// Advice is one thing that needs a person, and what to do.
type Advice struct {
	Key   string `json:"key"`
	Bad   bool   `json:"bad"` // the server does not do its work; otherwise a hint
	What  string `json:"what"`
	Do    string `json:"do"`
	Links []Link `json:"-"`
}

type Link struct{ Text, Href string }

type Report struct {
	OK      bool            `json:"ok"` // nothing keeps the server from its work
	At      time.Time       `json:"at"`
	Since   time.Time       `json:"since"`
	Kinds   []Kind          `json:"runs"`
	Running []store.Run     `json:"running"`
	Waiting []store.Waiting `json:"waiting"`
	Failed  []store.Run     `json:"last_failed"`
	// Sites is what the scans say about the websites, which is not the server's fault.
	Sites    map[string]int `json:"sites"`
	DiskFree int64          `json:"disk_free_bytes,omitempty"`
	Advice   []Advice       `json:"advice"`
}

// Look puts the report together for the time since then.
func Look(ctx context.Context, st *store.Store, dataDir string, l Limits, since time.Time) (*Report, error) {
	now := time.Now()
	r := &Report{OK: true, At: now.UTC(), Since: since.UTC(), Running: []store.Run{}, Failed: []store.Run{}, Advice: []Advice{}, DiskFree: diskFree(dataDir)}
	runs, err := st.Runs(ctx, since)
	if err != nil {
		return nil, err
	}
	if r.Waiting, err = st.WaitingRuns(ctx); err != nil {
		return nil, err
	}
	if r.Sites, err = st.Outcomes(ctx, since); err != nil {
		return nil, err
	}
	lost, projects, err := st.Undelivered(ctx, since)
	if err != nil {
		return nil, err
	}
	r.count(runs)
	r.advise(l, now, lost, projects)
	if len(r.Failed) > 20 {
		r.Failed = r.Failed[:20]
	}
	for _, a := range r.Advice {
		r.OK = r.OK && !a.Bad
	}
	return r, nil
}

// count sorts the runs of the period by kind and by how they ended.
func (r *Report) count(runs []store.Run) {
	for _, kind := range []string{store.RunScan, store.RunAudit, store.RunRecon} {
		k := Kind{Kind: kind, Ends: map[string]int{}}
		var wait, took, cpu []time.Duration
		for _, x := range runs {
			if x.Kind != kind {
				continue
			}
			if x.End == "" {
				r.Running = append(r.Running, x)
				if x.StartedAt.Before(r.Since) {
					continue
				}
			} else {
				k.Ends[x.End]++
			}
			wait = append(wait, x.StartedAt.Sub(x.ReadyAt))
			switch {
			case x.End == store.EndDone:
				k.Done++
				took = append(took, x.EndedAt.Sub(x.StartedAt))
				if x.CPU > 0 {
					cpu = append(cpu, x.CPU)
				}
			case x.End == store.EndCancelled:
				k.Cancelled++
			case store.Failed(x.End):
				k.Failed++
				r.Failed = append(r.Failed, x)
			}
			k.Memory = max(k.Memory, x.Memory)
		}
		k.Wait, k.Took, k.CPU = spread(wait), spread(took), spread(cpu)
		r.Kinds = append(r.Kinds, k)
	}
	slices.SortFunc(r.Failed, func(a, b store.Run) int { return b.StartedAt.Compare(a.StartedAt) })
}

func (r *Report) kind(name string) Kind {
	return r.Kinds[slices.IndexFunc(r.Kinds, func(k Kind) bool { return k.Kind == name })]
}

// Name is a kind of run for people.
func Name(kind string, n int) string {
	word := map[string]string{store.RunScan: "scan", store.RunAudit: "audit", store.RunRecon: "reconciliation"}[kind]
	if n != 1 {
		word += "s"
	}
	return word
}

// Page is where a run can be looked at.
func Page(x store.Run) string {
	switch x.Kind {
	case store.RunScan:
		return fmt.Sprintf("/scans/%d", x.JobID)
	case store.RunAudit:
		return fmt.Sprintf("/audits/%d", x.JobID)
	}
	return fmt.Sprintf("/projects/%d/recon", x.ProjectID)
}

func bytes(n int64) string {
	if n < 1<<30 {
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
}

func ago(d time.Duration) string {
	if d < 2*time.Hour {
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	return fmt.Sprintf("%d h", int(d.Hours()))
}

func (r *Report) advise(l Limits, now time.Time, lost int, projects []int64) {
	add := func(a Advice) { r.Advice = append(r.Advice, a) }
	limits := l.Of()
	for _, x := range r.Running {
		if d := now.Sub(x.StartedAt); d > limits[x.Kind] {
			add(Advice{Key: "stuck", Bad: true, What: fmt.Sprintf("The %s #%d has been running for %s, longer than any may.", Name(x.Kind, 1), x.JobID, ago(d)),
				Do: "The server gives it up by itself within a minute. If the page still says so after that, restart the server.", Links: []Link{{"Open it", Page(x)}}})
		}
	}
	for _, q := range []struct {
		kinds   []string
		workers int
		flag    string
	}{{[]string{store.RunScan}, l.Workers, "-workers"}, {[]string{store.RunAudit}, l.AuditWorkers, "-audit-workers"}, {[]string{store.RunRecon}, 1, ""}} {
		name := q.kinds[0]
		waiting, longest := 0, time.Duration(0)
		for _, x := range r.Waiting {
			if x.Kind == name {
				waiting++
				longest = max(longest, now.Sub(x.ReadyAt))
			}
		}
		running := 0
		for _, x := range r.Running {
			if x.Kind == name {
				running++
			}
		}
		switch {
		case waiting > 0 && running == 0 && longest > noWorker:
			add(Advice{Key: "nobody-works", Bad: true, What: fmt.Sprintf("%d %s waiting for %s, and none is running.", waiting, Name(name, waiting)+map[bool]string{true: " has been", false: " have been"}[waiting == 1], ago(longest)),
				Do: "Restart the server, and look for errors in its log first."})
		case longest > longWait:
			do := "Move the schedules of the projects apart, so that they do not all begin at the same time."
			if q.flag != "" {
				do += fmt.Sprintf(" With enough memory, more can run side by side: start the server with %s %d.", q.flag, max(1, q.workers)+1)
				if m := r.kind(name).Memory; m > 0 {
					do += fmt.Sprintf(" One needed up to %s.", bytes(m))
				}
			}
			add(Advice{Key: "long-queue", What: fmt.Sprintf("%d %s waiting, the longest for %s.", waiting, Name(name, waiting)+map[bool]string{true: " is", false: " are"}[waiting == 1], ago(longest)), Do: do})
		}
	}
	if r.DiskFree > 0 && r.DiskFree < lowDisk {
		add(Advice{Key: "disk", Bad: true, What: fmt.Sprintf("Only %s are free on the disk with the results.", bytes(r.DiskFree)),
			Do: "Make room, or start the server with -keep-days 90 to delete older results. Without room, results are lost."})
	}
	if lost > 0 {
		a := Advice{Key: "alerts", What: fmt.Sprintf("%d %s not delivered.", lost, map[bool]string{true: "alert was", false: "alerts were"}[lost == 1]), Do: "The project shows what the other side answered, and has a button to send them again."}
		for _, id := range projects {
			a.Links = append(a.Links, Link{fmt.Sprintf("Project %d", id), fmt.Sprintf("/projects/%d/messages", id)})
		}
		add(a)
	}
	for _, c := range causes {
		n := map[string]int{}
		all, last := 0, store.Run{}
		for _, x := range r.Failed {
			if x.End == c.end {
				if all == 0 {
					last = x
				}
				n[x.Kind]++
				all++
			}
		}
		if all == 0 {
			continue
		}
		what := ""
		for _, kind := range []string{store.RunScan, store.RunAudit, store.RunRecon} {
			if n[kind] > 0 {
				if what != "" {
					what += ", "
				}
				what += fmt.Sprintf("%d %s", n[kind], Name(kind, n[kind]))
			}
		}
		do := c.do
		if c.end == store.EndCrashed {
			if m := max(r.kind(store.RunScan).Memory, r.kind(store.RunAudit).Memory); m > 0 {
				do += fmt.Sprintf(" The largest run held %s.", bytes(m))
			}
		}
		add(Advice{Key: c.end, Bad: c.bad && now.Sub(last.StartedAt) < 24*time.Hour, What: what + " " + c.what, Do: do, Links: []Link{{"Open the last one", Page(last)}}})
	}
}

// causes says for each way to fail what it means and what helps. None of them says that tracking is broken.
var causes = []struct {
	end      string
	bad      bool
	what, do string
}{
	{store.EndInternal, true, "ended because the server could not store or read something.", "Look for free space on the disk and for errors in the log of the server, then run it again."},
	{store.EndStuck, true, "never came back and had to be given up.", "Restart the server. If it comes again, look at which project it is and run fewer devices or visits in it."},
	{store.EndCrashed, true, "ended without a result: the scanner or its browser broke off.", "Most often there was too little memory. Look at the end of scan.log in the files of the run, give the server more memory, or run less side by side."},
	{store.EndTimeout, false, "took too long and had to be ended.", "The site may be slow at that time: choose another hour. Otherwise use fewer devices or visits in one project, or give scans more time with -scan-timeout."},
	{store.EndStopped, false, "broke off because the server was stopped.", "Nothing is wrong with the site. A schedule goes on at its next time; anything else has to be started again."},
	{store.EndConfig, false, "could not begin: files or data of the project cannot be used.", "Open it, it names the line or the file. Correct that in the settings of the project."},
	{store.EndSite, false, "could not visit the site.", "Open the address in a browser. If it works there, the site may keep automatic visitors out."},
}

// Cause is how a run ended, for people.
func Cause(end string) string {
	return map[string]string{store.EndDone: "result", store.EndCancelled: "cancelled", store.EndTimeout: "took too long", store.EndConfig: "settings or data not usable", store.EndSite: "site not reached",
		store.EndCrashed: "scanner broke off", store.EndInternal: "not stored", store.EndStopped: "server stopped", store.EndStuck: "never came back"}[end]
}

// Keeper frees what is stuck, once a minute, and forgets the old part of the log.
type Keeper struct {
	Store  *store.Store
	Limits Limits
	Log    *slog.Logger
}

func (k *Keeper) Run(ctx context.Context) error {
	freed, err := k.Store.FreeStuck(ctx, k.Limits.Of())
	for _, x := range freed {
		k.Log.Error("gave up a run that never came back", "kind", x.Kind, "id", x.JobID, "started", x.StartedAt)
	}
	return err
}

func (k *Keeper) Loop(ctx context.Context) {
	for n := 0; ctx.Err() == nil; n++ {
		err := k.Run(ctx)
		if n%60 == 0 && err == nil {
			err = k.Store.TrimRunLog(ctx, time.Now())
		}
		if err != nil && ctx.Err() == nil {
			k.Log.Error("looking for stuck runs", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Minute):
		}
	}
}
