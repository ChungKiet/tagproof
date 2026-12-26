package api

import (
	"html"
	"net/http"
	"regexp"
	"strings"
)

// A page is written once, for somebody who may do everything on it. For the others, the forms and links they may not use
// are taken out before it is sent. The table of routes decides, the same one that refuses the request, so a page cannot
// offer what is then refused, and a new button needs no thought about roles. This is for the eye only: the gate protects.

var (
	reForm    = regexp.MustCompile(`(?s)<form\b([^>]*)>.*?</form>`)
	reLink    = regexp.MustCompile(`(?s)<a\b([^>]*)>(.*?)</a>`)
	reButton  = regexp.MustCompile(`(?s)<button\b([^>]*)>.*?</button>`)
	reAttr    = regexp.MustCompile(`\b(id|class|action|method|href|form)="([^"]*)"`)
	reMarkup  = regexp.MustCompile(`<[^>]*>`)
	reSection = regexp.MustCompile(`(?s)<section\b[^>]*>.*?</section>`)
	reHeading = regexp.MustCompile(`<div class="panel-h">[^\n]*</div>`)
	reClosed  = regexp.MustCompile(`</summary>\s*</details>`)
)

func attrs(tag string) map[string]string {
	out := map[string]string{}
	for _, m := range reAttr.FindAllStringSubmatch(tag, -1) {
		if _, ok := out[m[1]]; !ok {
			out[m[1]] = html.UnescapeString(m[2])
		}
	}
	return out
}

func (s *Server) trim(r *http.Request, a *access, page string) string {
	gone := map[string]bool{} // forms by id: a button elsewhere can belong to one
	page = reForm.ReplaceAllStringFunc(page, func(form string) string {
		open := attrs(form[:strings.IndexByte(form, '>')])
		method, action := strings.ToUpper(open["method"]), open["action"]
		if method == "" {
			method = http.MethodGet
		}
		if action == "" || action[0] == '?' {
			action = r.URL.Path
		}
		if s.allowed(a, method, action) {
			return form
		}
		if open["id"] != "" {
			gone[open["id"]] = true
		}
		return ""
	})
	if len(gone) > 0 {
		page = reButton.ReplaceAllStringFunc(page, func(button string) string {
			if gone[attrs(button[:strings.IndexByte(button, '>')])["form"]] {
				return ""
			}
			return button
		})
	}
	page = reLink.ReplaceAllStringFunc(page, func(link string) string {
		end := strings.IndexByte(link, '>')
		open := attrs(link[:end])
		if s.allowed(a, http.MethodGet, open["href"]) {
			return link
		}
		// In a sentence the words stay; a button, a tab or an entry of the menu goes.
		if inner := link[end+1 : len(link)-len("</a>")]; strings.HasPrefix(inner, "<u>") {
			return reMarkup.ReplaceAllString(inner, "")
		}
		return ""
	})
	return emptied(page)
}

// emptied removes the frames that have nothing in them any more: a fold with a title only, a panel with a heading only.
func emptied(page string) string {
	for {
		end := reClosed.FindStringIndex(page)
		if end == nil {
			break
		}
		start := strings.LastIndex(page[:end[0]], "<details")
		if start < 0 {
			break
		}
		page = page[:start] + page[end[1]:]
	}
	return reSection.ReplaceAllStringFunc(page, func(section string) string {
		body := reHeading.ReplaceAllString(section[strings.IndexByte(section, '>')+1:len(section)-len("</section>")], "")
		if !strings.Contains(body, "<img") && !strings.Contains(body, "<svg") && strings.TrimSpace(reMarkup.ReplaceAllString(body, "")) == "" {
			return ""
		}
		return section
	})
}
