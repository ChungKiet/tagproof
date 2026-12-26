package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// DescribeJob is what a scan would be given.
type DescribeJob struct {
	Journeys, Plan string
	BaseURL        string
	Devices        []string
	// ServerEvents: calls of the site's backend are received, so what the plan says about them is checked.
	ServerEvents bool
}

// Requirement is one event the site has to send. Written by src/describe.ts.
type Requirement struct {
	ID       string   `json:"id"`
	Tool     string   `json:"tool"`
	Event    string   `json:"event"`
	Label    string   `json:"label"`
	To       string   `json:"to"` // measurement or pixel id; empty: any
	Must     []string `json:"must"`
	On       []string `json:"on"`
	When     []string `json:"when"`
	Gaps     []string `json:"gaps"`
	Optional bool     `json:"optional"`
}

// Name is what the tools call it.
func (r Requirement) Name() string { return r.Tool + " " + r.Event }

type BaselineVisit struct {
	Name    string   `json:"name"`
	Devices []string `json:"devices"`
	Order   bool     `json:"order"`
	Steps   []struct {
		Name    string   `json:"name"`
		Expects []string `json:"expects"`
	} `json:"steps"`
}

// Baseline is what every scan of a project is compared with, in words.
type Baseline struct {
	Site         string          `json:"site"`
	Devices      []string        `json:"devices"`
	Requirements []Requirement   `json:"requirements"`
	Cookies      []string        `json:"cookies"`
	Other        []string        `json:"other"`
	Visits       []BaselineVisit `json:"visits"`
}

func (c *CLI) Describe(ctx context.Context, job DescribeJob) (*Baseline, error) {
	dir, err := os.MkdirTemp("", "tagproof-describe-")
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
	args := []string{c.Script, "describe", "--json", "-j", j, "-p", p}
	if job.BaseURL != "" {
		args = append(args, "--base-url="+job.BaseURL)
	}
	if len(job.Devices) > 0 {
		args = append(args, "--devices="+strings.Join(job.Devices, ","))
	}
	if job.ServerEvents {
		args = append(args, "--server-events")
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
	var b Baseline
	if err := json.Unmarshal(stdout.Bytes(), &b); err != nil {
		return nil, fmt.Errorf("describe: %w", err)
	}
	return &b, nil
}
