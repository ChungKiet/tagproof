// Package scanner runs the TagProof CLI (Node + Playwright) for a project.
// The Go service owns scheduling and history; the browser work and the rules stay in one place, the CLI.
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
	// AllowPrivate lets the browsers reach localhost and private networks (your own staging site).
	AllowPrivate bool
	OutDir       string // report.html / report.json / report.md / junit.xml / scan.log go here
	// ServerRelay, when set, is a local URL serving the backend's server-side calls received during
	// the scan (see package ingest); the CLI drains it after each journey (`--server-relay`).
	ServerRelay string
	// Part is called when a visit begins, gets on, ends or stops.
	Part func(report.Part)
	// Used is told at the end what the run took.
	Used func(Usage)
}

type Scanner interface {
	// Validate checks a plan and journeys without opening a browser.
	Validate(ctx context.Context, journeys, plan string) error
	// Describe says in words what a plan and journeys require.
	Describe(ctx context.Context, job DescribeJob) (*Baseline, error)
	// UpgradePlan brings the checks of a newer audit into a plan and journeys in use.
	UpgradePlan(ctx context.Context, job UpgradeJob) (*PlanUpgrade, error)
	// DraftPlan writes a plan and journeys from requirements a person chose. auditFile lends the steps.
	DraftPlan(ctx context.Context, auditFile string, choices PlanChoices) (*PlanDraft, error)
	// Preset takes the files of one shop as the start for another, without what belongs to the first alone.
	Preset(ctx context.Context, journeys, plan, site string) (*Preset, error)
	// Run executes the scan and returns the parsed report.json.
	Run(ctx context.Context, job Job) (*report.Report, error)
}

// ConfigError means the project configuration is invalid (CLI exit code 2).
type ConfigError struct {
	Msg string
	// Slow: nothing is wrong with the settings, the site took too long.
	Slow bool
}

func (e *ConfigError) Error() string { return e.Msg }

// CLI runs `node <cli.js> ...`.
type CLI struct {
	Node    string        // node binary, default "node"
	Script  string        // path to dist/cli.js
	Timeout time.Duration // per scan, default 15m
	// AuditTimeout ends an audit that hangs, default 8m. The CLI itself starts nothing new after 5m.
	AuditTimeout time.Duration
}

// passed says which environment variables the CLI and its browsers get: what programs need to start, and nothing else.
// A list of what to leave out would miss the next secret (the password of the mail server, a key of the host).
func passed(name string) bool {
	name = strings.ToUpper(name) // Windows does not care about case
	switch name {
	case "PATH", "HOME", "TMPDIR", "TMP", "TEMP", "TZ", "LANG", "LANGUAGE", "DISPLAY", "LD_LIBRARY_PATH", "FONTCONFIG_FILE", "FONTCONFIG_PATH",
		"NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "SSL_CERT_DIR",
		"SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC", "PATHEXT", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA",
		"PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMW6432", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "OS":
		return true
	}
	return strings.HasPrefix(name, "LC_") || strings.HasPrefix(name, "XDG_") || name == "PLAYWRIGHT_BROWSERS_PATH"
}

func cleanEnv(env []string) []string {
	return slices.DeleteFunc(env, func(v string) bool { name, _, _ := strings.Cut(v, "="); return !passed(name) })
}

// command prepares a run of the CLI. Browsers under it open strangers' pages, so they do not get our secrets,
// and when time is up the CLI is asked to stop first: it closes its browsers, which killing it would leave behind.
func (c *CLI) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.node(), args...)
	cmd.Env = append(cleanEnv(os.Environ()), "NO_COLOR=1", "TAGPROOF_PARENT_PIPE=1")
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

	args := []string{c.Script, "run", "-j", j, "-p", p, "-o", job.OutDir, "--fail-on", "never", "--progress-json"}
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
	if !job.AllowPrivate {
		args = append(args, "--public-only")
	}
	cmd := c.command(ctx, args...)
	out := output{part: job.Part}
	cmd.Stdout, cmd.Stderr = &out, &out // one writer for both, so it is never called twice at once
	runErr := run(cmd, job.Used)
	out.end()
	_ = os.WriteFile(filepath.Join(job.OutDir, "scan.log"), out.Bytes(), 0o644)

	if ctx.Err() == context.DeadlineExceeded {
		return nil, &TimeoutError{"scan", timeout}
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

// output keeps what the CLI prints and takes out the lines that say how far it got.
type output struct {
	bytes.Buffer
	line []byte
	part func(report.Part)
}

func (o *output) Write(b []byte) (int, error) {
	o.line = append(o.line, b...)
	for {
		i := bytes.IndexByte(o.line, '\n')
		if i < 0 {
			return len(b), nil
		}
		o.take(o.line[:i+1])
		o.line = o.line[i+1:]
	}
}

func (o *output) take(line []byte) {
	var p struct {
		Part *report.Part `json:"part"`
	}
	if bytes.HasPrefix(line, []byte(`{"part":`)) && json.Unmarshal(line, &p) == nil && p.Part != nil {
		if o.part != nil {
			o.part(*p.Part)
		}
		return
	}
	o.Buffer.Write(line)
}

// end keeps a last line without an end.
func (o *output) end() { o.take(o.line); o.line = nil }
