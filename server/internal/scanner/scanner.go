// Package scanner runs the TagProof CLI (Node + Playwright) for a project.
// The Go service owns scheduling and history; the browser work and the rules stay in one place, the CLI.
package scanner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/report"
)

// Job is what one scan needs.
type Job struct {
	Journeys string   // journeys YAML
	Plan     string   // tracking plan YAML
	BaseURL  string   // optional override
	Devices  []string // optional override
	// AllowOrders runs the journeys that place an order, once. Without it the CLI leaves them out.
	AllowOrders bool
	OutDir      string // report.html / report.json / report.md / junit.xml / scan.log go here
	// ServerRelay, when set, is a local URL serving the backend's server-side calls received during
	// the scan (see package ingest); the CLI drains it after each journey (`--server-relay`).
	ServerRelay string
}

type Scanner interface {
	// Validate checks a plan and journeys without opening a browser.
	Validate(ctx context.Context, journeys, plan string) error
	// UpgradePlan brings the checks of a newer audit into a plan and journeys in use.
	UpgradePlan(ctx context.Context, job UpgradeJob) (*PlanUpgrade, error)
	// DraftPlan writes a plan and journeys from requirements a person chose. auditFile lends the steps.
	DraftPlan(ctx context.Context, auditFile string, choices PlanChoices) (*PlanDraft, error)
	// Run executes the scan and returns the parsed report.json.
	Run(ctx context.Context, job Job) (*report.Report, error)
}

// ConfigError means the project configuration is invalid (CLI exit code 2).
type ConfigError struct{ Msg string }

func (e *ConfigError) Error() string { return e.Msg }

// CLI runs `node <cli.js> ...`.
type CLI struct {
	Node    string        // node binary, default "node"
	Script  string        // path to dist/cli.js
	Timeout time.Duration // per scan, default 15m
	// AuditTimeout ends an audit that hangs, default 8m. The CLI itself starts nothing new after 5m.
	AuditTimeout time.Duration
}

// command prepares a run of the CLI. Browsers under it open strangers' pages, so they do not get our secrets,
// and when time is up the CLI is asked to stop first: it closes its browsers, which killing it would leave behind.
func (c *CLI) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.node(), args...)
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "TAGPROOF_API_TOKEN=") }), "NO_COLOR=1", "TAGPROOF_PARENT_PIPE=1")
	// Nothing is ever written to this pipe. The CLI sees it close when this server is killed, and stops too,
	// instead of working on as an orphan. Wait closes it.
	_, _ = cmd.StdinPipe()
	cmd.Cancel = func() error { return stop(cmd.Process) }
	cmd.WaitDelay = 10 * time.Second
	return cmd
}

func (c *CLI) node() string {
	if c.Node == "" {
		return "node"
	}
	return c.Node
}

func writeInputs(dir, journeys, plan string) (string, string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	j, p := filepath.Join(dir, "journeys.yaml"), filepath.Join(dir, "tracking-plan.yaml")
	if err := os.WriteFile(j, []byte(journeys), 0o644); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(p, []byte(plan), 0o644); err != nil {
		return "", "", err
	}
	return j, p, nil
}

// tail keeps the end of the CLI output for error messages, with the server's working folder
// removed so messages say "tracking-plan.yaml: ..." and do not reveal server paths.
func tail(b []byte, n int, dir string) string {
	s := string(b)
	for _, d := range []string{dir, filepath.ToSlash(dir)} {
		s = strings.ReplaceAll(s, d+string(filepath.Separator), "")
		s = strings.ReplaceAll(s, d+"/", "")
	}
	s = strings.TrimSpace(s)
	if len(s) > n {
		s = "…" + s[len(s)-n:]
	}
	return s
}

func (c *CLI) Validate(ctx context.Context, journeys, plan string) error {
	dir, err := os.MkdirTemp("", "tagproof-validate-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	j, p, err := writeInputs(dir, journeys, plan)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := c.command(ctx, c.Script, "validate", "-p", p, "-j", j)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return &ConfigError{Msg: tail(out, 2000, dir)}
	}
	return err
}

func (c *CLI) Run(ctx context.Context, job Job) (*report.Report, error) {
	j, p, err := writeInputs(job.OutDir, job.Journeys, job.Plan)
	if err != nil {
		return nil, err
	}
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 15 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	args := []string{c.Script, "run", "-j", j, "-p", p, "-o", job.OutDir, "--fail-on", "never"}
	if job.BaseURL != "" {
		args = append(args, "-b", job.BaseURL)
	}
	if len(job.Devices) > 0 {
		args = append(args, "-d", strings.Join(job.Devices, ","))
	}
	if job.ServerRelay != "" {
		args = append(args, "--server-relay", job.ServerRelay)
	}
	if job.AllowOrders {
		args = append(args, "--allow-orders")
	}
	cmd := c.command(ctx, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	runErr := cmd.Run()
	_ = os.WriteFile(filepath.Join(job.OutDir, "scan.log"), out.Bytes(), 0o644)

	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("scan timed out after %s", timeout)
	}
	var exit *exec.ExitError
	if errors.As(runErr, &exit) && exit.ExitCode() == 2 {
		return nil, &ConfigError{Msg: tail(out.Bytes(), 2000, job.OutDir)}
	}
	if runErr != nil {
		return nil, fmt.Errorf("tagproof CLI failed: %v: %s", runErr, tail(out.Bytes(), 2000, job.OutDir))
	}
	return report.Load(filepath.Join(job.OutDir, "report.json"))
}
