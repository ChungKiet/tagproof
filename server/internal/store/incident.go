package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/report"
)

// An incident is one problem over time: from the first scan that saw it to the scan that proves it repaired. It is known
// by its project and by the rule, what the rule is about, the journey, the step and the device. While it is open, seeing
// it again is no news. It ends only when a scan did the same thing to the end and did not see it.

const (
	IncidentOpen   = "open"
	IncidentFixed  = "fixed"
	IncidentClosed = "closed" // gone, but the settings changed, so nothing proves a repair

	KindTracking = "tracking" // the site sends something wrong, or not at all
	KindCheck    = "check"    // a part could not be checked
	KindScanner  = "scanner"  // no result at all
)

const (
	// flapping: a problem that comes back this soon has not really been away.
	flapping = 7 * 24 * time.Hour
	// proofs is how many clean scans in a row end such a problem.
	proofs = 3
)

const couldNotRun = "could_not_run"

type Incident struct {
	ID        int64  `json:"id"`
	ProjectID int64  `json:"project_id"`
	Kind      string `json:"kind"`
	State     string `json:"state"`
	diff.Finding
	// Times counts how often it came back shortly after it was gone; 1 is the first time.
	Times int `json:"times"`
	// Clean counts the scans in a row that no longer saw it, of the Needed that end it.
	Clean     int        `json:"clean"`
	Needed    int        `json:"needed"`
	Seen      int        `json:"seen"` // scans that saw it
	Note      string     `json:"note,omitempty"`
	FirstScan int64      `json:"first_scan"`
	FirstAt   time.Time  `json:"first_at"`
	LastScan  int64      `json:"last_scan"`
	LastAt    time.Time  `json:"last_at"`
	EndScan   int64      `json:"end_scan,omitempty"`
	EndAt     *time.Time `json:"end_at,omitempty"`
	// Before is the last scan that ended it earlier, 0 when this is the first time ever.
	Before int64 `json:"before,omitempty"`

	key, setup string
}

const incidentSchema = `
CREATE TABLE IF NOT EXISTS incidents (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  project_id  INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  key         TEXT NOT NULL,    -- fingerprint#step
  kind        TEXT NOT NULL,
  state       TEXT NOT NULL,
  fingerprint TEXT NOT NULL,
  rule        TEXT NOT NULL,
  severity    TEXT NOT NULL,
  journey     TEXT NOT NULL,
  device      TEXT NOT NULL,
  step        INTEGER NOT NULL, -- from 1; 0: the whole journey
  event       TEXT NOT NULL,
  message     TEXT NOT NULL,
  times       INTEGER NOT NULL DEFAULT 1,
  clean       INTEGER NOT NULL DEFAULT 0,
  needed      INTEGER NOT NULL DEFAULT 1,
  seen        INTEGER NOT NULL DEFAULT 1,
  note        TEXT NOT NULL DEFAULT '',
  setup       TEXT NOT NULL,    -- of the last scan that saw it
  first_scan  INTEGER NOT NULL,
  first_at    INTEGER NOT NULL,
  last_scan   INTEGER NOT NULL,
  last_at     INTEGER NOT NULL,
  end_scan    INTEGER NOT NULL DEFAULT 0,
  end_at      INTEGER,
  before      INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS incidents_open ON incidents(project_id, key) WHERE state='open';
CREATE INDEX IF NOT EXISTS incidents_project ON incidents(project_id, key, id);
`

const incidentCols = `id, project_id, key, kind, state, fingerprint, rule, severity, journey, device, step, event, message, times, clean, needed, seen, note, setup, first_scan, first_at, last_scan, last_at, end_scan, end_at, before`

func scanIncidents(rows *sql.Rows, err error) ([]Incident, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Incident{}
	for rows.Next() {
		var x Incident
		var first, last int64
		var end sql.NullInt64
		if err := rows.Scan(&x.ID, &x.ProjectID, &x.key, &x.Kind, &x.State, &x.Fingerprint, &x.Rule, &x.Severity, &x.Journey, &x.Device, &x.Step, &x.Event, &x.Message,
			&x.Times, &x.Clean, &x.Needed, &x.Seen, &x.Note, &x.setup, &x.FirstScan, &first, &x.LastScan, &last, &x.EndScan, &end, &x.Before); err != nil {
			return nil, err
		}
		x.FirstAt, x.LastAt, x.EndAt = time.UnixMilli(first).UTC(), time.UnixMilli(last).UTC(), fromUnix(end)
		out = append(out, x)
	}
	return out, rows.Err()
}

func incidentKey(f diff.Finding) string { return fmt.Sprintf("%s#%d", f.Fingerprint, f.Step) }

// old marks the key of an incident from before this table existed: of such a problem only the first step is known.
const oldKey = "#old"

// seeIncidents opens the incidents of what the last scan of each project found, so that an upgrade does not report every
// known problem as new.
func seeIncidents(db *sql.DB) error {
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='incidents'`).Scan(&n); err != nil {
		return err
	}
	if _, err := db.Exec(incidentSchema); err != nil || n > 0 {
		return err
	}
	_, err := db.Exec(`
INSERT INTO incidents (project_id, key, kind, state, fingerprint, rule, severity, journey, device, step, event, message, setup, first_scan, first_at, last_scan, last_at)
SELECT s.project_id, i.fingerprint || '` + oldKey + `', CASE WHEN i.rule IN ('` + diff.StepFailed + `','` + diff.NotChecked + `') THEN 'check' ELSE 'tracking' END, 'open',
       i.fingerprint, i.rule, i.severity, i.journey, i.device, coalesce(i.step_index+1, 0), i.plan_event, i.message, s.setup, s.id, coalesce(s.finished_at, s.queued_at), s.id, coalesce(s.finished_at, s.queued_at)
FROM scans s JOIN issues i ON i.scan_id=s.id
WHERE s.id=(SELECT max(id) FROM scans WHERE project_id=s.project_id AND status IN ('passed','failed','incomplete')) AND (i.severity='error' OR i.rule='` + diff.NotChecked + `')
GROUP BY s.project_id, i.fingerprint;
INSERT INTO incidents (project_id, key, kind, state, fingerprint, rule, severity, journey, device, step, event, message, setup, first_scan, first_at, last_scan, last_at)
SELECT project_id, '` + couldNotRun + `', 'scanner', 'open', '` + couldNotRun + `', '` + couldNotRun + `', 'error', '', '', 0, '', message, setup, id, coalesce(finished_at, queued_at), id, coalesce(finished_at, queued_at)
FROM scans s WHERE status='error' AND id=(SELECT max(id) FROM scans WHERE project_id=s.project_id AND status IN ('passed','failed','incomplete','error'))`)
	return err
}

// incidentsOf lists what a report says that is worth following: errors, and what could not be checked. A problem seen in
// several steps is one for each of them: repaired in one place, it can still be there in another.
func incidentsOf(rep *report.Report) (now map[string]Incident, order []string, all []diff.Finding) {
	now = map[string]Incident{}
	for _, i := range rep.Issues {
		f := diff.Finding{Fingerprint: i.Key(), Rule: i.Rule, Severity: i.Severity, Message: i.Message, Journey: i.Journey, Device: i.Device, Event: i.PlanEvent}
		steps := i.Steps
		if len(steps) == 0 {
			steps = []int{-1}
			if i.StepIndex != nil {
				steps[0] = *i.StepIndex
			}
		}
		for n, at := range steps {
			f.Step = at + 1
			if n == 0 {
				all = append(all, f)
			}
			x := Incident{Finding: f, Kind: KindTracking, key: incidentKey(f)}
			if i.Rule == diff.StepFailed || i.Rule == diff.NotChecked {
				x.Kind = KindCheck
			}
			if _, twice := now[x.key]; twice {
				continue
			}
			now[x.key] = x
			order = append(order, x.key)
		}
	}
	return now, order, all
}

// follow brings the incidents of a project up to date with a scan that finished. It is part of storing the result.
func follow(ctx context.Context, tx *sql.Tx, sc *Scan, rep *report.Report) error {
	at := time.Now()
	setup := sc.Setup + "@" + rep.Tool.Version
	now, order, all := incidentsOf(rep)
	unproven := diff.Absence(all)
	open, err := scanIncidents(tx.QueryContext(ctx, `SELECT `+incidentCols+` FROM incidents WHERE project_id=? AND state='open' ORDER BY id`, sc.ProjectID))
	if err != nil {
		return err
	}
	// Two workers can finish in another order than they started. An older scan still says what it saw, but it does not end
	// anything.
	var late bool
	if err := tx.QueryRowContext(ctx, `SELECT count(*)>0 FROM scans WHERE project_id=? AND id>? AND status IN (?,?,?)`, sc.ProjectID, sc.ID, StatusPassed, StatusFailed, StatusIncomplete).Scan(&late); err != nil {
		return err
	}
	known := map[string]bool{}
	for _, x := range open {
		if x.key == x.Fingerprint+oldKey {
			// From before: it stands for every step in which it is seen now.
			for _, k := range order {
				if y := now[k]; y.Fingerprint == x.Fingerprint && counts(y.Finding) {
					known[k] = true
					if err := insertIncident(ctx, tx, y, x.FirstScan, x.FirstAt, sc, at, setup, 1, 0); err != nil {
						return err
					}
				}
			}
			if slices.ContainsFunc(order, func(k string) bool { return known[k] && now[k].Fingerprint == x.Fingerprint }) {
				if _, err := tx.ExecContext(ctx, `DELETE FROM incidents WHERE id=?`, x.ID); err != nil {
					return err
				}
				continue
			}
		}
		if y, seen := now[x.key]; seen {
			known[x.key] = true
			note, clean := "", 0
			if !counts(y.Finding) { // the same finding, but this time it proves nothing
				note, clean = "it was seen again, but only as a warning", x.Clean
			}
			if _, err := tx.ExecContext(ctx, `UPDATE incidents SET message=?, seen=seen+1, clean=?, note=?, setup=CASE WHEN last_scan<?4 THEN ?5 ELSE setup END, last_scan=max(last_scan, ?4), last_at=? WHERE id=?`,
				y.Message, clean, note, sc.ID, setup, unix(at), x.ID); err != nil {
				return err
			}
			continue
		}
		if late {
			continue
		}
		why := ""
		if x.Kind != KindScanner {
			why = unproven(x.Finding)
		}
		switch {
		case why != "":
			err = noteIncident(ctx, tx, x, x.Clean, "scan #"+fmt.Sprint(sc.ID)+" says nothing about it: "+why)
		case x.Kind != KindScanner && !sameSetup(x.setup, setup):
			why = "the website, devices, journeys or plan of the project were changed"
			if base(x.setup) == base(setup) {
				why = "TagProof itself was updated"
			}
			err = endIncident(ctx, tx, x, IncidentClosed, sc, at, "no longer seen, but "+why+" in between, so nothing proves a repair")
		case x.Clean+1 < x.Needed:
			err = noteIncident(ctx, tx, x, x.Clean+1, "")
		default:
			err = endIncident(ctx, tx, x, IncidentFixed, sc, at, "")
		}
		if err != nil {
			return err
		}
	}
	for _, k := range order {
		if x := now[k]; !known[k] && counts(x.Finding) {
			if err := openIncident(ctx, tx, x, sc, at, setup); err != nil {
				return err
			}
		}
	}
	return nil
}

// counts says which findings are followed: warnings are advice.
func counts(f diff.Finding) bool { return f.Severity == "error" || f.Rule == diff.NotChecked }

func base(setup string) string {
	for i := len(setup) - 1; i >= 0; i-- {
		if setup[i] == '@' {
			return setup[:i]
		}
	}
	return setup
}

// sameSetup compares what two scans were told to do, and with which version. An older scan did not note the version.
func sameSetup(was, now string) bool { return was == now || was == base(now) }

func openIncident(ctx context.Context, tx *sql.Tx, x Incident, sc *Scan, at time.Time, setup string) error {
	times, before := 1, int64(0)
	last, err := scanIncidents(tx.QueryContext(ctx, `SELECT `+incidentCols+` FROM incidents WHERE project_id=? AND key=? AND state<>'open' ORDER BY id DESC LIMIT 1`, sc.ProjectID, x.key))
	if err != nil {
		return err
	}
	if len(last) > 0 {
		before = last[0].EndScan
		if last[0].EndAt != nil && at.Sub(*last[0].EndAt) < flapping {
			times = last[0].Times + 1
		}
	}
	return insertIncident(ctx, tx, x, sc.ID, at, sc, at, setup, times, before)
}

func insertIncident(ctx context.Context, tx *sql.Tx, x Incident, firstScan int64, firstAt time.Time, sc *Scan, at time.Time, setup string, times int, before int64) error {
	needed := 1
	if times > 1 {
		needed = proofs
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO incidents (project_id, key, kind, state, fingerprint, rule, severity, journey, device, step, event, message, times, needed, setup, first_scan, first_at, last_scan, last_at, before)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		sc.ProjectID, x.key, x.Kind, IncidentOpen, x.Fingerprint, x.Rule, x.Severity, x.Journey, x.Device, x.Step, x.Event, x.Message, times, needed, setup, firstScan, unix(firstAt), sc.ID, unix(at), before)
	return err
}

func noteIncident(ctx context.Context, tx *sql.Tx, x Incident, clean int, note string) error {
	_, err := tx.ExecContext(ctx, `UPDATE incidents SET clean=?, note=? WHERE id=?`, clean, note, x.ID)
	return err
}

func endIncident(ctx context.Context, tx *sql.Tx, x Incident, state string, sc *Scan, at time.Time, note string) error {
	_, err := tx.ExecContext(ctx, `UPDATE incidents SET state=?, clean=clean+1, note=?, end_scan=?, end_at=? WHERE id=?`, state, note, sc.ID, unix(at), x.ID)
	return err
}

// followFailure opens the incident of a scan that gave no result. The tracking incidents stay as they are.
func followFailure(ctx context.Context, tx *sql.Tx, sc *Scan, msg string) error {
	at := unix(time.Now())
	res, err := tx.ExecContext(ctx, `UPDATE incidents SET message=?, seen=seen+1, clean=0, last_scan=max(last_scan, ?), last_at=? WHERE project_id=? AND key=? AND state='open'`, msg, sc.ID, at, sc.ProjectID, couldNotRun)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	x := Incident{Kind: KindScanner, key: couldNotRun, Finding: diff.Finding{Fingerprint: couldNotRun, Rule: couldNotRun, Severity: "error", Message: msg}}
	return openIncident(ctx, tx, x, sc, time.UnixMilli(at), sc.Setup)
}

// Incidents lists the incidents of a project, the newest first: the open ones, or the ones that ended.
func (s *Store) Incidents(ctx context.Context, projectID int64, open bool, limit int) ([]Incident, error) {
	q := `state<>'open' ORDER BY end_at DESC, id DESC`
	if open {
		q = `state='open' ORDER BY CASE kind WHEN 'scanner' THEN 0 WHEN 'tracking' THEN 1 ELSE 2 END, first_at DESC, id`
	}
	return scanIncidents(s.read.QueryContext(ctx, `SELECT `+incidentCols+` FROM incidents WHERE project_id=? AND `+q+` LIMIT ?`, projectID, limit))
}

// ScanIncidents says what a scan changed: the incidents it opened and the ones it ended.
func (s *Store) ScanIncidents(ctx context.Context, scanID int64) (opened, ended []Incident, err error) {
	if opened, err = scanIncidents(s.read.QueryContext(ctx, `SELECT `+incidentCols+` FROM incidents WHERE first_scan=? ORDER BY id`, scanID)); err != nil {
		return nil, nil, err
	}
	ended, err = scanIncidents(s.read.QueryContext(ctx, `SELECT `+incidentCols+` FROM incidents WHERE end_scan=? ORDER BY id`, scanID))
	return opened, ended, err
}

// IncidentsDuring lists what was wrong on the site at some time between the two: tracking problems only, the oldest first.
func (s *Store) IncidentsDuring(ctx context.Context, projectID int64, from, to time.Time) ([]Incident, error) {
	return scanIncidents(s.read.QueryContext(ctx, `SELECT `+incidentCols+` FROM incidents WHERE project_id=? AND kind=? AND first_at<=? AND (end_at IS NULL OR end_at>=?)
		ORDER BY first_at, id LIMIT 500`, projectID, KindTracking, unix(to), unix(from)))
}
