// Package report reads the report.json written by the TagProof CLI.
// Only the fields the service needs are decoded; the file itself is kept on disk.
package report

import (
	"encoding/json"
	"fmt"
	"os"

	"tagproof/server/internal/diff"
)

type Report struct {
	Tool      struct{ Name, Version string } `json:"tool"`
	Plan      string                         `json:"plan"`
	BaseURL   string                         `json:"baseUrl"`
	StartedAt string                         `json:"startedAt"`
	Duration  int64                          `json:"durationMs"`
	Runs      []Run                          `json:"runs"`
	Issues    []Issue                        `json:"issues"`
	Coverage  []Coverage                     `json:"coverage"`
	Summary   Summary                        `json:"summary"`
	// Server is set when the scan collected server-side events (CAPI / MP / Events API).
	Server *Server `json:"server,omitempty"`
}

// Coverage is a planned event and what came of it.
type Coverage struct {
	PlanEvent string `json:"planEvent"`
	Observed  int    `json:"observed"`
	// Devices says where the event is required and what came of it: sent, missing or not_checked.
	Devices []CoverageDevice `json:"devices"`
}

type CoverageDevice struct {
	Device string `json:"device"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type Server struct {
	Sink            string `json:"sink"`
	Events          int    `json:"events"`
	UnknownRequests []struct {
		Method string `json:"method"`
		URL    string `json:"url"`
	} `json:"unknownRequests"`
}

type Summary struct {
	Runs     int  `json:"runs"`
	Hits     int  `json:"hits"`
	Errors   int  `json:"errors"`
	Warnings int  `json:"warnings"`
	Passed   bool `json:"passed"`
	// Status is passed, failed or incomplete (a step could not run or a required event could not be checked, and the
	// rest has no tracking error).
	// Empty in reports written before it existed.
	Status string `json:"status"`
}

type Run struct {
	Journey string `json:"journey"`
	Device  string `json:"device"`
	Browser string `json:"browser"`
	Hits    []Hit  `json:"hits"`
	Steps   []struct {
		Label string `json:"label"`
		OK    bool   `json:"ok"`
	} `json:"steps"`
	// ServerHits are only decoded for counting; nil when the scan had no server-side events.
	ServerHits []struct {
		Destination string `json:"destination"`
		Event       string `json:"event"`
	} `json:"serverHits,omitempty"`
}

type Hit struct {
	Destination string          `json:"destination"`
	Event       string          `json:"event"`
	StepIndex   int             `json:"stepIndex"`
	PageURL     string          `json:"pageUrl"`
	Params      json.RawMessage `json:"params"`
}

type Issue struct {
	Fingerprint string `json:"fingerprint"`
	Rule        string `json:"rule"`
	Severity    string `json:"severity"`
	Message     string `json:"message"`
	Journey     string `json:"journey"`
	Device      string `json:"device"`
	StepIndex   *int   `json:"stepIndex,omitempty"`
	Steps       []int  `json:"steps,omitempty"` // every step it was seen in, when there is more than one
	PlanEvent   string `json:"planEvent,omitempty"`
	// Where is missing in older reports and for issues of a whole run.
	Where *diff.Where `json:"where,omitempty"`
}

// Key returns the fingerprint, or a fallback for reports written before fingerprints existed.
func (i Issue) Key() string {
	if i.Fingerprint != "" {
		return i.Fingerprint
	}
	step := ""
	if i.StepIndex != nil {
		step = fmt.Sprint(*i.StepIndex)
	}
	return i.Journey + "|" + i.Device + "|" + i.Rule + "|" + i.PlanEvent + "|" + step
}

func Load(path string) (*Report, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r Report
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &r, nil
}
