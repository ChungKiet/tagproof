package health

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/store"
)

var now = time.Now().UTC()

// a run that began a while ago, waited and took so long.
func aRun(kind string, id int64, ago, waited, took time.Duration, end string) store.Run {
	x := store.Run{Kind: kind, JobID: id, ProjectID: 7, StartedAt: now.Add(-ago), ReadyAt: now.Add(-ago - waited), End: end, CPU: took / 2, Memory: id << 20}
	if end != "" {
		t := x.StartedAt.Add(took)
		x.EndedAt = &t
	}
	return x
}

func build(l Limits, runs []store.Run, change func(*Report)) *Report {
	r := &Report{OK: true, Since: now.Add(-24 * time.Hour)}
	if change != nil {
		change(r)
	}
	r.count(runs)
	r.advise(l, now, 0, nil)
	return r
}

func advice(r *Report, key string) *Advice {
	for i := range r.Advice {
		if r.Advice[i].Key == key {
			return &r.Advice[i]
		}
	}
	return nil
}

func TestNumbers(t *testing.T) {
	var runs []store.Run
	for i := range 100 { // 1 to 100 seconds, waited twice as long
		d := time.Duration(i+1) * time.Second
		runs = append(runs, aRun(store.RunScan, int64(i+1), time.Hour, 2*d, d, store.EndDone))
	}
	runs = append(runs,
		aRun(store.RunScan, 900, time.Hour, 0, 15*time.Minute, store.EndTimeout),
		aRun(store.RunScan, 901, time.Hour, 0, time.Second, store.EndCancelled),
		aRun(store.RunAudit, 1, time.Hour, time.Second, 90*time.Second, store.EndDone))
	r := build(Limits{}, runs, nil)
	k := r.kind(store.RunScan)
	if k.Done != 100 || k.Failed != 1 || k.Cancelled != 1 || k.Memory != 901<<20 {
		t.Fatalf("%+v", k)
	}
	// Only runs with a result count for how long one takes: one that was cut off says nothing about that.
	if k.Took != (Spread{100, 50, 95, 100}) || k.CPU.P95 != 47.5 || k.Took.Few() {
		t.Fatalf("%+v %+v", k.Took, k.CPU)
	}
	if k.Wait.N != 102 || k.Wait.Max != 200 {
		t.Fatalf("%+v", k.Wait)
	}
	a := r.kind(store.RunAudit)
	if a.Took != (Spread{1, 90, 90, 90}) || !a.Took.Few() || r.kind(store.RunRecon).Took.N != 0 {
		t.Fatalf("%+v", a)
	}
	if len(r.Failed) != 1 || r.Failed[0].JobID != 900 {
		t.Fatalf("a cancelled run is no failure: %+v", r.Failed)
	}
}

// Every way to fail has words, a way to help and the right weight.
func TestEachCauseHasAdvice(t *testing.T) {
	for end, bad := range map[string]bool{store.EndInternal: true, store.EndStuck: true, store.EndCrashed: true, store.EndTimeout: false, store.EndStopped: false, store.EndConfig: false, store.EndSite: false} {
		r := build(Limits{}, []store.Run{aRun(store.RunScan, 5, time.Hour, 0, time.Minute, end), aRun(store.RunScan, 6, 2*time.Hour, 0, time.Minute, end), aRun(store.RunAudit, 9, 3*time.Hour, 0, time.Minute, end)}, nil)
		a := advice(r, end)
		if a == nil || len(r.Advice) != 1 || a.Bad != bad || !strings.HasPrefix(a.What, "2 scans, 1 audit ") || a.Do == "" || a.Links[0].Href != "/scans/5" || Cause(end) == "" || !store.Failed(end) {
			t.Errorf("%s: %+v", end, a)
		}
	}
	// A crash of last week is a hint, not an alarm.
	old := build(Limits{}, []store.Run{aRun(store.RunScan, 5, 30*time.Hour, 0, time.Minute, store.EndCrashed)}, func(r *Report) { r.Since = now.Add(-7 * 24 * time.Hour) })
	if a := advice(old, store.EndCrashed); a == nil || a.Bad {
		t.Fatalf("%+v", a)
	}
}

func TestStuckAndWaiting(t *testing.T) {
	l := Limits{Workers: 1, Scan: 10 * time.Minute}
	fine := build(l, []store.Run{aRun(store.RunScan, 5, 12*time.Minute, 0, 0, "")}, nil)
	if len(fine.Advice) != 0 || len(fine.Running) != 1 {
		t.Fatalf("still closing its browsers: %+v", fine.Advice)
	}
	stuck := build(l, []store.Run{aRun(store.RunScan, 5, 14*time.Minute, 0, 0, "")}, nil)
	if a := advice(stuck, "stuck"); a == nil || !a.Bad || !strings.Contains(a.What, "#5 has been running for 14 min") {
		t.Fatalf("%+v", stuck.Advice)
	}
	waits := func(d time.Duration, kinds ...string) func(*Report) {
		return func(r *Report) {
			for i, k := range kinds {
				r.Waiting = append(r.Waiting, store.Waiting{Kind: k, JobID: int64(i), ReadyAt: now.Add(-d)})
			}
		}
	}
	idle := build(l, nil, waits(3*time.Minute, store.RunScan))
	if a := advice(idle, "nobody-works"); a == nil || !a.Bad || !strings.HasPrefix(a.What, "1 scan has been waiting for 3 min") {
		t.Fatalf("%+v", idle.Advice)
	}
	if just := build(l, nil, waits(time.Second, store.RunScan)); len(just.Advice) != 0 {
		t.Fatalf("%+v", just.Advice)
	}
	busy := build(l, []store.Run{aRun(store.RunScan, 5, time.Minute, 0, 0, ""), aRun(store.RunScan, 300, time.Hour, 0, time.Minute, store.EndDone)}, waits(40*time.Minute, store.RunScan, store.RunScan))
	if a := advice(busy, "long-queue"); a == nil || a.Bad || !strings.Contains(a.What, "2 scans are waiting, the longest for 40 min") || !strings.Contains(a.Do, "-workers 2") || !strings.Contains(a.Do, "300 MB") {
		t.Fatalf("%+v", busy.Advice)
	}
	// Audits have their own workers: a scan that runs does not mean that audits are worked on.
	if two := build(l, []store.Run{aRun(store.RunScan, 5, time.Minute, 0, 0, "")}, waits(5*time.Minute, store.RunAudit)); advice(two, "nobody-works") == nil {
		t.Fatalf("%+v", two.Advice)
	}
}

func TestDiskAndAlerts(t *testing.T) {
	r := build(Limits{}, nil, func(r *Report) { r.DiskFree = 500 << 20 })
	if a := advice(r, "disk"); a == nil || !a.Bad || !strings.Contains(a.What, "500 MB") {
		t.Fatalf("%+v", r.Advice)
	}
	r = &Report{}
	r.count(nil)
	r.advise(Limits{}, now, 3, []int64{4, 9})
	if a := advice(r, "alerts"); a == nil || a.Bad || a.What != "3 alerts were not delivered." || fmt.Sprint(a.Links) != "[{Project 4 /projects/4/messages} {Project 9 /projects/9/messages}]" {
		t.Fatalf("%+v", r.Advice)
	}
	if diskFree(t.TempDir()) <= 0 {
		t.Error("the free space of the disk is not known")
	}
}
