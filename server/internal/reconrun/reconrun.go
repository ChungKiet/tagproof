// Package reconrun builds a reconciliation report from files: orders, the purchases each tool
// recorded, and daily event counts. Shared by the tagproof-recon CLI and the service.
package reconrun

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"tagproof/server/internal/anomaly"
	"tagproof/server/internal/recon"
	"tagproof/server/internal/reconreport"
)

// Tracked is one tool's purchases: name (ga4, meta, ...) and file.
type Tracked struct {
	Name, File string
	MadeAt     time.Time // when the file was exported; zero: not known, so no order is too recent to judge
	Reading    recon.Reading
	Loaded     *recon.Purchases // from the tool itself, instead of a file
}

type Inputs struct {
	TraceID, Browser string
	Orders           string // orders CSV
	Reading          recon.Reading
	Loaded           *recon.Orders // from the shop itself, instead of a file
	Tracked          []Tracked     // .jsonl/.json/.ndjson = GA4 BigQuery export, otherwise CSV
	Daily            string        // daily event counts CSV; default: derived from a GA4 export
	Exclude          string        // order statuses to leave out, comma separated
	From             time.Time     // only orders on or after (zero: no limit)
	To               time.Time     // only orders before (zero: no limit)
	// WindowDays keeps only the last N days of orders, counted back from the newest order (0: all).
	WindowDays int
	Title      string
	MaxItems   int    // orders and purchases listed per group (0: the usual number)
	Ratios     string // funnel ratios to watch: "purchase/begin_checkout,..."
}

const (
	DefaultExclude = "cancelled,canceled,voided,refunded,test"
	DefaultRatios  = "purchase/begin_checkout,begin_checkout/add_to_cart,add_to_cart/view_item"
)

// IsGA4Export says whether a tracked file is read as a GA4 BigQuery export.
func IsGA4Export(file string) bool {
	switch strings.ToLower(filepath.Ext(file)) {
	case ".jsonl", ".json", ".ndjson":
		return true
	}
	return false
}

func Build(in Inputs) (reconreport.Report, error) {
	rep := reconreport.Report{Title: in.Title, Generated: time.Now()}
	if in.Browser != "" && in.TraceID == "" {
		return rep, errors.New("browser purchases require --trace-order")
	}
	if in.TraceID != "" && (recon.NormID(in.TraceID) == "" || (in.Orders == "" && in.Loaded == nil)) {
		return rep, errors.New("provide a valid trace ID and shop orders")
	}
	if in.Orders == "" && in.Loaded == nil && in.Daily == "" && len(in.Tracked) == 0 {
		return rep, errors.New("give orders with tracked purchases, and/or daily event counts")
	}
	tools := map[string]*recon.Purchases{}
	var names []string
	var daily recon.DailyCounts
	for _, t := range in.Tracked {
		if t.Loaded != nil {
			for i := range t.Loaded.List {
				t.Loaded.List[i].Destination = t.Name
			}
			tools[t.Name] = t.Loaded
			names = append(names, t.Name)
			continue
		}
		if t.Name == "" || t.File == "" {
			return rep, fmt.Errorf("tracked source needs a name and a file, got %q=%q", t.Name, t.File)
		}
		f, err := os.Open(t.File)
		if err != nil {
			return rep, err
		}
		var p *recon.Purchases
		delay := recon.ReportDelay
		if IsGA4Export(t.File) {
			var d recon.DailyCounts
			p, d, err = recon.LoadGA4Export(f)
			delay = recon.ExportDelay
			if daily == nil {
				daily = d
			}
		} else {
			p, err = recon.ReadPurchases(f, t.Name, t.Reading)
		}
		f.Close()
		if err != nil {
			return rep, fmt.Errorf("%s: %w", filepath.Base(t.File), err)
		}
		for i := range p.List {
			p.List[i].Destination = t.Name
		}
		p.MadeAt, p.Delay = t.MadeAt, delay
		tools[t.Name] = p
		names = append(names, t.Name)
	}
	if in.Orders != "" || in.Loaded != nil {
		if len(names) == 0 {
			return rep, errors.New("orders need at least one tracked source to compare with")
		}
		orders := in.Loaded
		if orders == nil {
			f, err := os.Open(in.Orders)
			if err != nil {
				return rep, err
			}
			orders, err = recon.ReadOrders(f, in.Reading)
			f.Close()
			if err != nil {
				return rep, fmt.Errorf("%s: %w", filepath.Base(in.Orders), err)
			}
		}
		opt := recon.DefaultOptions()
		opt.ExcludeStatuses = strings.Split(cmpOr(in.Exclude, DefaultExclude), ",")
		opt.From, opt.To = in.From, in.To
		if in.MaxItems > 0 {
			opt.MaxItems = in.MaxItems
		}
		if in.WindowDays > 0 && opt.From.IsZero() && len(orders.List) > 0 {
			newest := orders.List[0].Created
			for _, o := range orders.List {
				if o.Created.After(newest) {
					newest = o.Created
				}
			}
			y, m, d := newest.Date()
			opt.From = time.Date(y, m, d, 0, 0, 0, 0, newest.Location()).AddDate(0, 0, 1-in.WindowDays)
		}
		if in.TraceID != "" {
			if tools["ga4"] == nil {
				return rep, errors.New("an order trace requires --tracked ga4=FILE")
			}
			opt.Trace = &recon.TraceRequest{ID: in.TraceID}
			if in.Browser != "" {
				browser, err := readBrowser(in.Browser, in.Reading)
				if err != nil {
					return rep, err
				}
				opt.Trace.Browser = browser
			}
		}
		res := recon.Reconcile(orders, tools, names, opt)
		rep.Recon = &res
	}
	if in.Daily != "" {
		f, err := os.Open(in.Daily)
		if err != nil {
			return rep, err
		}
		daily, err = recon.LoadDailyCSV(f)
		f.Close()
		if err != nil {
			return rep, fmt.Errorf("%s: %w", filepath.Base(in.Daily), err)
		}
	}
	if daily != nil {
		var ratios [][2]string
		for _, r := range strings.Split(cmpOr(in.Ratios, DefaultRatios), ",") {
			if a, b, ok := strings.Cut(strings.TrimSpace(r), "/"); ok {
				ratios = append(ratios, [2]string{strings.TrimSpace(a), strings.TrimSpace(b)})
			}
		}
		res := anomaly.Detect(daily, ratios, anomaly.DefaultOptions())
		rep.Anomaly = &res
	}
	return rep, nil
}

func cmpOr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// Write saves report.html and report.json in out.
func Write(rep reconreport.Report, out string) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	h, err := os.Create(filepath.Join(out, "report.html"))
	if err != nil {
		return err
	}
	if err := reconreport.Render(h, rep); err != nil {
		h.Close()
		return err
	}
	if err := h.Close(); err != nil {
		return err
	}
	j, _ := json.MarshalIndent(rep, "", "  ")
	return os.WriteFile(filepath.Join(out, "report.json"), j, 0o644)
}
