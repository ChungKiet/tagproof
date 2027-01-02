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

	"tagproof/server/internal/report"
)

// AuditJob is one audit of a site from its address.
type AuditJob struct {
	URL           string
	Product       string // address of the product to put in the cart; empty: the audit looks for one
	OutDir        string // audit.html / audit.json / audit.pdf / journeys.yaml / tracking-plan.yaml go here
	BrandName     string
	BrandLogo     string // image file
	Compare       string // audit.json of an earlier audit of the site, or empty
	SameOrigin    bool   // keep page navigation on the approved storefront
	NoScreenshots bool   // omit page images from visitor reports
	AllowPrivate  bool   // let the browser reach localhost and private networks
	// TestLead fills in the site's contact form and sends it once. Only when the owner of the site asked for it.
	TestLead bool
	// Seen is called with facts that are certain while the audit still runs.
	Seen func(fact string)
	// Progress is called with 0-100 and a sentence saying what is happening.
	Progress func(percent int, message string)
	// Part is called when a part of the audit begins, gets on, ends or stops.
	Part func(report.Part)
	// Used is told at the end what the audit took.
	Used func(Usage)
}

// Sighting is one place where a finding was seen. Addresses arrive masked.
type Sighting struct {
	Visit   string `json:"visit"`
	Device  string `json:"device"`
	Step    string `json:"step"`
	N       int    `json:"n"`       // place of the step in its visit, from 1; 0 for a page that was only opened
	Consent string `json:"consent"` // what the visitor had chosen by then
	URL     string `json:"url"`
	At      string `json:"at"`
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
	// Certainty is "confirmed" or "check": a sign that needs a look, never an error. Empty in reports of older versions.
	Certainty string `json:"certainty,omitempty"`
	Verify    string `json:"verify,omitempty"` // how to see it with one's own eyes
	// Seen is empty in reports of older versions.
	Seen []Sighting `json:"seen,omitempty"`
	// Ticket is the finding as a text to hand over.
	Ticket string `json:"ticket,omitempty"`
}

// NeedsLook says the audit could not prove this finding.
func (f AuditFinding) NeedsLook() bool { return f.Certainty == "check" }

// AuditLead is one way to get in touch, and whether a tool learns when somebody uses it.
type AuditLead struct {
	Kind   string `json:"kind"` // phone | chat | form | booking
	Name   string `json:"name"`
	Result string `json:"result"` // measured | not_measured | not_tested
	Note   string `json:"note"`
}

type AuditArea struct {
	Area   string `json:"area"`
	Status string `json:"status"`
	Note   string `json:"note"`
}

// ComparedFinding is a finding of this audit or of the earlier one.
type ComparedFinding struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Severity string `json:"severity"`
	Why      string `json:"why,omitempty"`
}

// Compared is an audit against an earlier one of the same site. Only Fixed was looked at again and found gone.
type Compared struct {
	At     string            `json:"at"`
	Fixed  []ComparedFinding `json:"fixed"`
	Open   []ComparedFinding `json:"open"`
	Fresh  []ComparedFinding `json:"fresh"`
	Unsure []ComparedFinding `json:"unsure"`
	Notes  []string          `json:"notes"`
}

// AuditCell is what one tool was sent at one stage of a shop on one device. Count is nil where the stage was not reached.
type AuditCell struct {
	Vendor string `json:"vendor"`
	Stage  string `json:"stage"`
	Device string `json:"device"`
	Count  *int   `json:"count"`
}

// The scanner records click observations separately from verified conversions.
type ButtonCheck struct {
	Kind      string `json:"kind"`
	Label     string `json:"label"`
	Device    string `json:"device"`
	Suggested string `json:"suggested"`
	Status    string `json:"status"`
	Detail    string `json:"detail"`
}

type SiteProfile struct {
	Type    string        `json:"type"`
	Reason  string        `json:"reason"`
	Buttons []ButtonCheck `json:"buttons"`
}

// AuditReport is the part of audit.json the service uses.
type AuditReport struct {
	Profile  *SiteProfile `json:"profile,omitempty"`
	URL      string       `json:"url"`
	Title    string       `json:"title"`
	Platform *string      `json:"platform"`
	IsShop   bool         `json:"isShop"`
	Product  *struct {
		Path   string `json:"path"`
		Chosen bool   `json:"chosen"` // picked by a person
	} `json:"product"`
	Banner struct {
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
	Matrix   []AuditCell    `json:"matrix"`
	Leads    []AuditLead    `json:"leads"`
	Pages    struct {
		Visited int `json:"visited"`
	} `json:"pages"`
	StartedAt string            `json:"startedAt"`
	Visits    []json.RawMessage `json:"visits"`
	Compared  *Compared         `json:"compared"`
	Limits    []string          `json:"limits"`
	Summary   struct {
		Errors   int  `json:"errors"`
		Warnings int  `json:"warnings"`
		Checks   int  `json:"checks"` // of the warnings: how many need a look first
		Passed   bool `json:"passed"`
		// Next is the one thing to do now, NotChecked what nobody should take for checked. Empty in older reports.
		Next       string   `json:"next"`
		NotChecked []string `json:"notChecked"`
	} `json:"summary"`
}

// Comparable says a later audit can be compared with this report.
func (r *AuditReport) Comparable() bool { return r.StartedAt != "" && len(r.Visits) > 0 }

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
	timeout := c.AuditTimeout
	if timeout == 0 {
		timeout = 8 * time.Minute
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
	if job.SameOrigin {
		args = append(args, "--same-origin")
	}
	if job.NoScreenshots {
		args = append(args, "--no-screenshots")
	}
	if job.Product != "" {
		args = append(args, "--product="+job.Product)
	}
	if job.Compare != "" {
		args = append(args, "--compare="+job.Compare)
	}
	if job.AllowPrivate {
		args = append(args, "--allow-private")
	}
	if job.TestLead {
		args = append(args, "--test-lead")
	}
	args = append(args, "--", job.URL)

	cmd := c.command(ctx, args...)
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
				Progress *int         `json:"progress"`
				Message  string       `json:"message"`
				Error    string       `json:"error"`
				Seen     string       `json:"seen"`
				Part     *report.Part `json:"part"`
			}
			isJSON := json.Unmarshal(sc.Bytes(), &p) == nil
			if isJSON && p.Error != "" {
				siteErr = p.Error
			}
			if isJSON && p.Part != nil {
				if job.Part != nil {
					job.Part(*p.Part)
				}
				continue
			}
			if isJSON && p.Seen != "" {
				fmt.Fprintf(&log, "     %s\n", p.Seen)
				if job.Seen != nil {
					job.Seen(p.Seen)
				}
				continue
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
	runErr := run(cmd, job.Used)
	pw.Close()
	<-read
	log.Write(stderr.Bytes())
	_ = os.WriteFile(filepath.Join(job.OutDir, "audit.log"), log.Bytes(), 0o644)

	if ctx.Err() == context.DeadlineExceeded {
		return nil, &ConfigError{Slow: true, Msg: fmt.Sprintf("The site answered so slowly that the audit was not done after %d minutes. Try again when the site is less busy.", int(timeout.Round(time.Minute).Minutes()))}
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
