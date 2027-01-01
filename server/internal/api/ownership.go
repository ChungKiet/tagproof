package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Evidence of DNS control at a point in time only. Never grants scan, order,
// cross-project or workspace permissions.
type domainProof struct {
	Host, Token, Result string
	Checked             time.Time
}

func (p domainProof) Name() string  { return "_tagproof." + p.Host }
func (p domainProof) Value() string { return "tagproof-verification=" + p.Token }
func (p domainProof) Verified() bool {
	age := time.Since(p.Checked)
	return p.Token != "" && p.Result == "matched" && age >= 0 && age < 30*24*time.Hour
}
func (p domainProof) When() string { return p.Checked.UTC().Format("02 Jan 2006 · 15:04 UTC") }

var domainLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func proofHost(raw string) string {
	clean, err := siteURL(raw, false)
	if err != nil {
		return ""
	}
	u, err := url.Parse(clean)
	if err != nil {
		return ""
	}
	host := strings.TrimSuffix(u.Hostname(), ".")
	if len("_tagproof."+host) > 253 || net.ParseIP(host) != nil {
		return ""
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if !domainLabel.MatchString(label) {
			return ""
		}
	}
	last := labels[len(labels)-1]
	if !strings.ContainsAny(last, "abcdefghijklmnopqrstuvwxyz") || slices.Contains([]string{"localhost", "local", "internal", "onion", "arpa", "lan", "home"}, last) {
		return ""
	}
	return host
}

func proofKey(id int64) string { return fmt.Sprintf("domain-proof-%d", id) }
func readProof(raw, host string) domainProof {
	var p domainProof
	if host == "" || json.Unmarshal([]byte(raw), &p) != nil || p.Host != host || p.Token == "" {
		return domainProof{Host: host}
	}
	return p
}

type txtQuery func(context.Context, string) ([]string, error)

func (p *domainProof) check(ctx context.Context, lookup txtQuery) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	records, err := lookup(ctx, p.Name()+".")
	p.Checked = time.Now().UTC()
	p.Result = "missing"
	if err != nil {
		if dns, ok := err.(*net.DNSError); !ok || !dns.IsNotFound {
			p.Result = "unavailable"
		}
	} else if slices.Contains(records, p.Value()) {
		p.Result = "matched"
	}
}

func (s *Server) uiOwnership(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	project := s.projectFor(w, r)
	if project == nil {
		return
	}
	host := proofHost(project.BaseURL)
	if host == "" || host != r.PostForm.Get("host") {
		http.Error(w, "Check the project site URL and reload.", 400)
		return
	}
	ctx, key := r.Context(), proofKey(project.ID)
	raw, err := s.Store.Setting(ctx, key)
	if err != nil {
		http.Error(w, "Cannot read domain status.", 500)
		return
	}
	p := readProof(raw, host)
	if p.Token != r.PostForm.Get("token") {
		http.Error(w, "The record changed. Reload the project.", 409)
		return
	}
	switch r.PostForm.Get("action") {
	case "generate":
		p = domainProof{Host: host, Token: rand.Text()}
	case "check":
		if p.Token == "" {
			http.Error(w, "Generate a record first.", 400)
			return
		}
		lookup := s.LookupTXT
		if lookup == nil {
			lookup = net.DefaultResolver.LookupTXT
		}
		p.check(ctx, lookup)
	default:
		http.Error(w, "Unknown verification action.", 400)
		return
	}
	data, err := json.Marshal(p)
	if err != nil {
		http.Error(w, "Cannot encode domain status.", 500)
		return
	}
	ok, err := s.Store.ReplaceSetting(ctx, key, raw, string(data))
	if err != nil {
		http.Error(w, "Cannot save domain status.", 500)
		return
	}
	if !ok {
		http.Error(w, "The record changed. Reload the project.", 409)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d?domain=1#domain", project.ID), http.StatusSeeOther)
}
