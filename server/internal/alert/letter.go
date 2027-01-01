package alert

import (
	"bytes"
	_ "embed"
	"html/template"
	"regexp"
	"strings"
)

// Letter is what an email says. Every email has the same few parts, so that nobody has to look for them: the answer, a
// sentence or two, one button, and why the reader gets it. Links and names in it are data and are escaped.
type Letter struct {
	Title       string   // the subject as well
	Lines       []string // paragraphs above the button
	Button, URL string
	Note        string // below the button: how long the link works
	More        []Link // less important ways to go on
	Foot        string // why the reader gets this
}

type Link struct{ Say, URL string }

// Text is the letter for programs that show no HTML.
func (l *Letter) Text() string {
	parts := append([]string{l.Title}, l.Lines...)
	if l.URL != "" {
		parts = append(parts, l.Button+":\n"+l.URL)
	}
	if l.Note != "" {
		parts = append(parts, l.Note)
	}
	for _, m := range l.More {
		parts = append(parts, m.Say+"\n"+m.URL)
	}
	return strings.Join(parts, "\n\n")
}

//go:embed letter.html
var letterHTML string

var letterPage = template.Must(template.New("letter").Parse(letterHTML))

// letterView is a letter, or an alert, taken apart for the page.
type letterView struct {
	Letter
	Groups          []letterGroup
	SignIn          bool
	SentFor, StopAt string
}

// letterGroup is a list of problems. Mark is the word before each: a state is a word, never a colour alone.
type letterGroup struct {
	Say, Mark string
	Wrong     bool
	Items     []string
	Rest      string // "…and 3 more"
}

// marks are the signs that alerts begin a line with. A chat shows them; in a subject line they look like advertising.
var marks = regexp.MustCompile(`(?m)^(?:❌|⚠️|✅|👋|📬|📉)\s*`)

// scanOf splits the first line of an alert, so that the heading holds the news and not the numbers of the scan.
var scanOf = regexp.MustCompile(`^(.+?) in scan #(\d+)[,.]? ?\(?(.*?)\)?\.?$`)

func plain(text string) string { return marks.ReplaceAllString(strings.ReplaceAll(text, "*", ""), "") }

// view takes the text of an alert apart: the first line is the answer, "• " are problems, the rest are sentences.
func (ev *Event) view() letterView {
	if ev.Letter != nil {
		return letterView{Letter: *ev.Letter}
	}
	v := letterView{Letter: Letter{URL: ev.ReportURL, Button: "Open the report", Foot: ev.Foot}, StopAt: ev.StopURL}
	switch ev.Kind {
	case "scan_error", "recon_error":
		v.Button = "See what happened"
	case "test", "account":
		v.Button = "Open TagProof"
	case "request":
		v.Button = "Open the request"
	}
	if ev.Foot == "" {
		v.SentFor, v.SignIn = ev.Project, ev.ReportURL != ""
	}
	mark, wrong := "", false
	switch ev.Kind {
	case "new_errors":
		mark, wrong = "Fix", true // red is for what is proven wrong
	case "recon_new":
		mark = "New"
	case "recovered":
		mark = "Fixed"
	}
	g := letterGroup{Mark: mark, Wrong: wrong}
	put := func() {
		if len(g.Items) > 0 {
			v.Groups = append(v.Groups, g)
		}
	}
	lines := strings.Split(plain(ev.Text), "\n")
	v.Title, _, _ = strings.Cut(lines[0], " · http")
	if m := scanOf.FindStringSubmatch(v.Title); m != nil {
		v.Title, v.Lines = m[1], []string{"Scan #" + m[2] + "."}
		if m[3] != "" {
			v.Lines[0] += " " + strings.ToUpper(m[3][:1]) + m[3][1:] + "."
		}
	}
	raw := strings.Split(ev.Text, "\n")
	for i, line := range lines[1:] {
		line = strings.TrimSpace(line)
		switch item, ok := strings.CutPrefix(line, "• "); {
		case line == "":
		case ok && strings.HasPrefix(item, "…and "):
			g.Rest = item
		case ok:
			g.Items = append(g.Items, item)
		case strings.HasPrefix(raw[i+1], "✅"): // what was repaired comes last, with a heading
			put()
			g = letterGroup{Say: line, Mark: "Fixed"}
		case isLink(line):
			if v.URL == "" {
				v.URL = line
			}
		default:
			v.Lines = append(v.Lines, line)
		}
	}
	put()
	return v
}

func isLink(s string) bool {
	return (strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")) && !strings.ContainsAny(s, " \t")
}

func (ev *Event) html() ([]byte, error) {
	var b bytes.Buffer
	err := letterPage.Execute(&b, ev.view())
	return b.Bytes(), err
}
