package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// UpgradeJob brings the checks of a newer audit into files that are in use.
type UpgradeJob struct {
	Journeys, Plan string
	From           string // folder of the newer audit
	Base           string // folder of the audit the files came from; empty when it is not known
}

// PlanUpgrade is the proposal. Nothing is added: both files are the ones that were given.
type PlanUpgrade struct {
	Journeys string   `json:"journeys"`
	Plan     string   `json:"plan"`
	Added    []string `json:"added"`
	Notes    []string `json:"notes"`
}

func (c *CLI) UpgradePlan(ctx context.Context, job UpgradeJob) (*PlanUpgrade, error) {
	dir, err := os.MkdirTemp("", "tagproof-upgrade-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	j, p, err := writeInputs(dir, job.Journeys, job.Plan)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	args := []string{c.Script, "upgrade-plan", "--json", "-j", j, "-p", p, "--from", job.From}
	if job.Base != "" {
		args = append(args, "--base", job.Base)
	}
	cmd := c.command(ctx, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && ctx.Err() == nil {
		return nil, &ConfigError{Msg: tail(stderr.Bytes(), 1000, dir)}
	}
	if err != nil {
		return nil, err
	}
	var up PlanUpgrade
	if err := json.Unmarshal(stdout.Bytes(), &up); err != nil {
		return nil, fmt.Errorf("upgrade-plan: %w", err)
	}
	return &up, nil
}
