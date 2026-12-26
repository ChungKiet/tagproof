package report

// Part is one part of an audit or a scan: what a person can follow while it runs, and what says afterwards where it stopped.
type Part struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"` // waiting | running | done | stopped | skipped
	Note  string `json:"note,omitempty"`
}
