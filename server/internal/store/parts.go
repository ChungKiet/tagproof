package store

import (
	"context"
	"encoding/json"
	"slices"

	"tagproof/server/internal/report"
)

// Part is one part of an audit or a scan.
type Part = report.Part

const maxParts = 200 // journeys × devices of one scan

// PutPart changes the part with this id, or adds it before the ones that still wait.
func PutPart(ps []Part, p Part) []Part {
	if i := slices.IndexFunc(ps, func(x Part) bool { return x.ID == p.ID }); i >= 0 {
		ps[i] = p
		return ps
	}
	if len(ps) >= maxParts {
		return ps
	}
	at := len(ps)
	if p.State != "waiting" {
		if i := slices.IndexFunc(ps, func(x Part) bool { return x.State == "waiting" }); i >= 0 {
			at = i
		}
	}
	return slices.Insert(ps, at, p)
}

// AuditParts and ScanParts keep how far a running check got.
func (s *Store) AuditParts(ctx context.Context, id int64, ps []Part) error {
	return s.saveParts(ctx, `UPDATE audits SET parts=? WHERE id=? AND status=?`, id, ps, AuditRunning)
}

func (s *Store) ScanParts(ctx context.Context, id int64, ps []Part) error {
	return s.saveParts(ctx, `UPDATE scans SET parts=? WHERE id=? AND status=?`, id, ps, StatusRunning)
}

func (s *Store) saveParts(ctx context.Context, query string, id int64, ps []Part, status string) error {
	b, err := json.Marshal(ps)
	if err == nil {
		_, err = s.db.ExecContext(ctx, query, string(b), id, status)
	}
	return err
}
