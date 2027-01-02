package api

import (
	"fmt"
	"html/template"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

// The reports of one-time audits, each as a small print of its sheet.

type printCard struct {
	store.Audit
	Sheet *sheet
	Say   string
	Hot   bool // something is proven wrong
	Note  string
}

// Reports of finished audits do not change, so their sheets are kept. A nil one is a report without a picture.
var auditSheets = struct {
	sync.Mutex
	m map[string]*sheet
}{m: map[string]*sheet{}}

// sheetOfAudit is the sheet of a finished audit, or nil. It is shared: nobody may mark it.
func sheetOfAudit(a *store.Audit) *sheet {
	if !a.Done() || a.ReportDir == "" {
		return nil
	}
	c := &auditSheets
	c.Lock()
	m, ok := c.m[a.ReportDir]
	c.Unlock()
	if ok {
		return m
	}
	rep, err := scanner.LoadAudit(filepath.Join(a.ReportDir, "audit.json"))
	if err != nil {
		return nil // it may only be missing for now
	}
	m = auditSheet(rep)
	c.Lock()
	if len(c.m) > 1000 {
		clear(c.m)
	}
	c.m[a.ReportDir] = m
	c.Unlock()
	return m
}

func printCards(as []store.Audit) []printCard {
	out := make([]printCard, 0, len(as))
	for i := range as {
		a := &as[i]
		c := printCard{Audit: *a, Say: gateOfAudit(*a).Label, Hot: a.Errors > 0}
		switch {
		case a.Status == store.AuditQueued:
			c.Note = "It starts as soon as a browser is free."
		case a.Status == store.AuditRunning:
			c.Say, c.Note = fmt.Sprintf("Checking, %d%%", a.Progress), strings.TrimRight(a.Stage, ". ")+". The report appears here in 1 to 3 minutes."
			if a.Stage == "" {
				c.Note = "The report appears here in 1 to 3 minutes."
			}
		case a.Status == store.AuditError:
			c.Note = a.Message
		default:
			c.Sheet = sheetOfAudit(a)
			if trackingHealth(a.Areas).Untracked {
				c.Say, c.Note = "No tracking found", "No tool was seen on this site, so there is nothing to print."
			} else if c.Sheet == nil {
				c.Note = "This report has no picture."
			}
			if c.Say == "No problem found" {
				c.Say = "Nothing to fix"
			}
		}
		out = append(out, c)
	}
	return out
}

// sayOfReports is the answer at the top of the list: how many there are, and the one that waits for the reader.
func sayOfReports(as []store.Audit, staff, more bool) shopSay {
	done, shared, active := 0, 0, 0
	var ask, open *store.Audit
	for i := range as {
		a := &as[i]
		if a.Active() {
			active++
		}
		if !a.Done() {
			continue
		}
		done++
		if a.ShareToken != "" && !a.ShareEnded(time.Now()) {
			shared++
		}
		if ask == nil && a.Asked() {
			ask = a
		}
		if open == nil && a.ApprovedAt == nil && !a.Public {
			open = a
		}
	}
	being := ""
	if active > 0 {
		being = fmt.Sprintf("%d %s being made. ", active, plural(active, "more is", "more are"))
	}
	if done == 0 {
		switch {
		case active > 0:
			return shopSay{"The first report is being made", "It lands on the table below in 1 to 3 minutes."}
		case staff:
			return shopSay{"No report yet", "Type the address of a shop. Its first report lands on the table below."}
		}
		return shopSay{"No report yet", "Your team has not run a check yet. Its reports will lie on the table below."}
	}
	count := fmt.Sprintf("%d %s", done, plural(done, "report", "reports"))
	if more {
		count = "The newest " + count
	}
	if !staff {
		return shopSay{count + " to read", being + "Open one to read it or to keep a copy."}
	}
	if shared > 0 {
		count += fmt.Sprintf(", %d shared", shared)
	}
	switch {
	case ask != nil:
		return shopSay{count, being + "A visitor of " + host(ask.URL) + " waits for your answer."}
	case open != nil:
		return shopSay{count, being + "The report of " + host(open.URL) + " is not approved yet."}
	}
	return shopSay{count, being + "Open one to read it, share it or plan what comes next."}
}

// hundredRows draws a number of points in four rows of dots.
func hundredRows(n int) template.HTML {
	n = min(100, max(0, n))
	got := ""
	for row := 0; n > 0; row, n = row+1, n-25 {
		got += fmt.Sprintf("M5 %dH%d", 5+10*row, 10*min(25, n)-4)
	}
	if got != "" {
		got = `<path class="got" d="` + got + `"/>`
	}
	return template.HTML(`<svg class="hund" viewBox="0 0 250 40" aria-hidden="true"><path class="rest" d="M5 5H246M5 15H246M5 25H246M5 35H246"/>` + got + `</svg>`)
}

// initials stand for a company without a logo.
func initials(name string) string {
	out := ""
	for _, w := range strings.Fields(name) {
		if len([]rune(out)) < 2 {
			out += strings.ToUpper(string([]rune(w)[:1]))
		}
	}
	return out
}
