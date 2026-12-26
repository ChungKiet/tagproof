package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// PlanChoices are the requirements a person chose for one site.
type PlanChoices struct {
	Site          string         `json:"site,omitempty"`
	ApprovedOn    string         `json:"approved_on,omitempty"`
	Address       string         `json:"address,omitempty"` // as it was typed: audit.json hides the keys in it
	MeasurementID string         `json:"measurement_id"`
	Actions       []string       `json:"actions"`
	Devices       []string       `json:"devices"` // computer, phone; nil: every device the audit used
	Value         bool           `json:"value"`
	Currency      string         `json:"currency"`
	Items         bool           `json:"items"`
	Once          bool           `json:"once"`
	Consent       string         `json:"consent"` // strict | cookieless | none
	Purchase      PurchaseChoice `json:"purchase"`
}

// PurchaseChoice is only used when Test is set: somebody allowed test orders.
type PurchaseChoice struct {
	Test  bool           `json:"test"`
	By    string         `json:"by"`
	Steps []PurchaseStep `json:"steps"`
}

type PurchaseStep struct {
	Do    string `json:"do"` // press | link | type | choose | box | option
	Name  string `json:"name"`
	Value string `json:"value"`
}

// DraftAction is what the audit can tell about an action. For information: it is never a requirement by itself.
type DraftAction struct {
	Event   string `json:"event"`
	Label   string `json:"label"`
	Reached bool   `json:"reached"`
	Seen    string `json:"seen"`
}

type DraftError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

type DraftRequirement struct {
	Label string   `json:"label"`
	Event string   `json:"event"`
	Must  []string `json:"must"`
	On    []string `json:"on"`
	Gaps  []string `json:"gaps"`
}

type DraftResult struct {
	Journeys     string             `json:"journeys"`
	Plan         string             `json:"plan"`
	Requirements []DraftRequirement `json:"requirements"`
	Consent      []string           `json:"consent"`
	Visits       []struct {
		Name  string `json:"name"`
		Steps []struct {
			Name    string   `json:"name"`
			Expects []string `json:"expects"`
		} `json:"steps"`
	} `json:"visits"`
	Untested []string `json:"untested"`
	// Unreachable counts requirements no visit gets to, per device: until one does, no scan can pass.
	Unreachable  int `json:"unreachable"`
	OrdersPerRun int `json:"ordersPerRun"`
}

// PlanDraft has no Result while something is missing or wrong; Errors says what.
type PlanDraft struct {
	Actions []DraftAction `json:"actions"`
	GA4IDs  []string      `json:"ga4Ids"`
	Banner  struct {
		Accept bool `json:"accept"`
		Reject bool `json:"reject"`
	} `json:"banner"`
	Errors []DraftError `json:"errors"`
	Result *DraftResult `json:"result"`
}

func (c *CLI) DraftPlan(ctx context.Context, auditFile string, choices PlanChoices) (*PlanDraft, error) {
	if choices.Actions == nil {
		choices.Actions = []string{}
	}
	if choices.Purchase.Steps == nil {
		choices.Purchase.Steps = []PurchaseStep{}
	}
	dir, err := os.MkdirTemp("", "tagproof-draft-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	b, err := json.Marshal(choices)
	if err != nil {
		return nil, err
	}
	file := filepath.Join(dir, "choices.json")
	if err := os.WriteFile(file, b, 0o600); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := c.command(ctx, c.Script, "plan-draft", "--from", auditFile, "--choices", file)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && ctx.Err() == nil {
		return nil, fmt.Errorf("plan-draft: %s", tail(stderr.Bytes(), 1000, dir))
	}
	if err != nil {
		return nil, err
	}
	var d PlanDraft
	if err := json.Unmarshal(stdout.Bytes(), &d); err != nil {
		return nil, fmt.Errorf("plan-draft: %w", err)
	}
	return &d, nil
}
