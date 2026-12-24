package scanner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// AuditJob is one audit of a site from its address.
type AuditJob struct {
	URL          string
	OutDir       string // audit.html / audit.json / audit.pdf / journeys.yaml / tracking-plan.yaml go here
	BrandName    string
	BrandLogo    string // image file
	AllowPrivate bool   // let the browser reach localhost and private networks
	// Progress is called with 0-100 and a sentence saying what is happening.
	Progress func(percent int, message string)
}

// AuditFinding is one problem of an audit, in plain words.
type AuditFinding struct {
	ID       string   `json:"id"`
	Area     string   `json:"area"`
	Severity string   `json:"severity"`
	Title    string   `json:"title"`
	What     string   `json:"what"`
	Impact   string   `json:"impact"`
	Fix      string   `json:"fix"`
	Evidence []string `json:"evidence"`
}

type AuditArea struct {
	Area   string `json:"area"`
	Status string `json:"status"`
	Note   string `json:"note"`
}

// AuditReport is the part of audit.json the service uses.
type AuditReport struct {
	URL      string  `json:"url"`
	Title    string  `json:"title"`
	Platform *string `json:"platform"`
	IsShop   bool    `json:"isShop"`
	Banner   struct {
		Found bool    `json:"found"`
		CMP   *string `json:"cmp"`
	} `json:"banner"`
	Tools []struct {
		Key  string   `json:"key"`
		Name string   `json:"name"`
		IDs  []string `json:"ids"`
		Hits int      `json:"hits"`
	} `json:"tools"`
	Findings []AuditFinding `json:"findings"`
	Areas    []AuditArea    `json:"areas"`
	Pages    struct {
		Visited int `json:"visited"`
	} `json:"pages"`
	Limits  []string `json:"limits"`
	Summary struct {
		Errors   int  `json:"errors"`
		Warnings int  `json:"warnings"`
		Passed   bool `json:"passed"`
	} `json:"summary"`
}

func LoadAudit(file string) (*AuditReport, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var r AuditReport
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("audit.json: %w", err)
	}
	return &r, nil
}

// Audit runs `tagproof audit <url>`. A site that cannot be audited gives a ConfigError with the CLI's explanation.
func (c *CLI) Audit(ctx context.Context, job AuditJob) (*AuditReport, error) {
	if err := os.MkdirAll(job.OutDir, 0o755); err != nil {
		return nil, err
	}
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 15 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	args := []string{c.Script, "audit", "-o", job.OutDir, "--pdf", "--progress-json", "--fail-on", "never"}
	// "--flag=value" and "--": text typed by people is never read as an option.
	if job.BrandName != "" {
		args = append(args, "--brand-name="+job.BrandName)
	}
	if job.BrandLogo != "" {
		args = append(args, "--brand-logo="+job.BrandLogo)
	}
	if job.AllowPrivate {
		args = append(args, "--allow-private")
	}
	args = append(args, "--", job.URL)

	cmd := exec.CommandContext(ctx, c.node(), args...)
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	cmd.WaitDelay = 10 * time.Second // a browser that outlives node must not keep us waiting on its pipes
	var log bytes.Buffer
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	var siteErr string // what is wrong with the site or its address, for the person who typed it
	read := make(chan struct{})
	go func() {
		defer close(read)
		sc := bufio.NewScanner(pr)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var p struct {
				Progress *int   `json:"progress"`
				Message  string `json:"message"`
				Error    string `json:"error"`
			}
			isJSON := json.Unmarshal(sc.Bytes(), &p) == nil
			if isJSON && p.Error != "" {
				siteErr = p.Error
			}
			if isJSON && p.Progress != nil {
				fmt.Fprintf(&log, "%3d%% %s\n", *p.Progress, p.Message)
				if job.Progress != nil {
					job.Progress(min(max(*p.Progress, 0), 100), p.Message)
				}
				continue
			}
			log.Write(sc.Bytes())
			log.WriteByte('\n')
		}
		_, _ = io.Copy(io.Discard, pr) // keep draining if a line was too long
	}()
	runErr := cmd.Run()
	pw.Close()
	<-read
	log.Write(stderr.Bytes())
	_ = os.WriteFile(filepath.Join(job.OutDir, "audit.log"), log.Bytes(), 0o644)

	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("the audit took longer than %s and was stopped", timeout)
	}
	var exit *exec.ExitError
	if errors.As(runErr, &exit) && siteErr != "" {
		return nil, &ConfigError{Msg: siteErr}
	}
	if runErr != nil {
		return nil, fmt.Errorf("tagproof CLI failed: %v: %s", runErr, tail(stderr.Bytes(), 1000, job.OutDir))
	}
	return LoadAudit(filepath.Join(job.OutDir, "audit.json"))
}
