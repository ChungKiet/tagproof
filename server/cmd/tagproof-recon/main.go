// tagproof-recon measures how much real data tracking loses.
//
//	tagproof-recon report --orders orders.csv --tracked ga4=ga4_export.jsonl --tracked meta=meta.csv [--daily daily.csv] --out recon-report
//	tagproof-recon demo --out recon-demo
//
// It joins real orders with the purchases GA4, Meta (or any tool) recorded, breaks the gaps down by
// device, browser, channel and day, and flags unusual days in event volumes and funnel ratios.
// Output: report.html (for people) and report.json (for tools).
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"tagproof/server/internal/recon"
	"tagproof/server/internal/recon/demo"
	"tagproof/server/internal/reconreport"
	"tagproof/server/internal/reconrun"
)

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func usage() {
	fmt.Fprint(os.Stderr, `tagproof-recon: how much data does your tracking lose?

Commands:
  report   reconcile orders with tracked purchases and/or find unusual days
  demo     generate a sample shop with known tracking problems and report on it

Run "tagproof-recon <command> -h" for options.
`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "report":
		err = cmdReport(os.Args[2:])
	case "demo":
		err = cmdDemo(os.Args[2:])
	case "-h", "--help", "help":
		usage()
		return
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

type inputs struct {
	traceID, browser, ga4At string
	orders                  string
	tracked                 multi
	daily                   string
	exclude                 string
	from                    string
	to                      string
	title                   string
	out                     string
	ratios                  string
	zone                    string
	items                   int
}

func (in *inputs) flags(fs *flag.FlagSet) {
	fs.StringVar(&in.ga4At, "ga4-exported-at", "", "GA4 export timestamp (RFC3339), defaults to the last modification time of the GA4 file")
	fs.StringVar(&in.traceID, "trace-order", "", "trace one shop ID through the GA4 comparison")
	fs.StringVar(&in.browser, "browser-purchases", "", "optional browser GA4 purchase CSV or TagProof scan report.json")
	fs.StringVar(&in.orders, "orders", "", "orders CSV (Shopify/WooCommerce export or any CSV with order id, date, total)")
	fs.Var(&in.tracked, "tracked", "name=file with the purchases a tool recorded; repeatable. .jsonl/.json = GA4 BigQuery export, otherwise CSV (transaction_id, value, currency, timestamp)")
	fs.StringVar(&in.daily, "daily", "", "daily event counts CSV (date, event, count); default: derived from a GA4 export")
	fs.StringVar(&in.exclude, "exclude-status", "cancelled,canceled,voided,refunded,test", "order statuses to leave out")
	fs.StringVar(&in.from, "from", "", "only orders on or after this date (YYYY-MM-DD)")
	fs.StringVar(&in.to, "to", "", "only orders before this date (YYYY-MM-DD)")
	fs.StringVar(&in.zone, "timezone", "UTC", "time zone of times that are written without one, e.g. Asia/Ho_Chi_Minh")
	fs.StringVar(&in.title, "title", "Orders and tracking", "report title")
	fs.StringVar(&in.out, "out", "recon-report", "output directory")
	fs.StringVar(&in.ratios, "ratios", "purchase/begin_checkout,begin_checkout/add_to_cart,add_to_cart/view_item", "funnel ratios to watch")
}

func build(in inputs) (reconreport.Report, error) {
	zone, err := time.LoadLocation(in.zone)
	if err != nil {
		return reconreport.Report{}, fmt.Errorf("unknown time zone %q (write it like Asia/Ho_Chi_Minh)", in.zone)
	}
	r := reconrun.Inputs{TraceID: in.traceID, Browser: in.browser, Orders: in.orders, Reading: recon.Reading{Zone: zone}, MaxItems: in.items, Daily: in.daily, Exclude: in.exclude, Title: in.title, Ratios: in.ratios}
	for _, t := range in.tracked {
		name, file, ok := strings.Cut(t, "=")
		if !ok || name == "" || file == "" {
			return reconreport.Report{}, fmt.Errorf("--tracked must be name=file, got %q", t)
		}
		tr := reconrun.Tracked{Name: name, File: file, Reading: recon.Reading{Zone: zone}}
		if st, err := os.Stat(file); err == nil {
			tr.MadeAt = st.ModTime()
		}
		if name == "ga4" && in.ga4At != "" {
			tr.MadeAt, err = time.Parse(time.RFC3339, in.ga4At)
			if err != nil || tr.MadeAt.IsZero() || tr.MadeAt.After(time.Now()) {
				return reconreport.Report{}, fmt.Errorf("--ga4-exported-at requires a past RFC3339 timestamp")
			}
		}
		r.Tracked = append(r.Tracked, tr)
	}
	for _, p := range []struct {
		s string
		t *time.Time
	}{{in.from, &r.From}, {in.to, &r.To}} {
		if p.s != "" {
			t, err := time.Parse(time.DateOnly, p.s)
			if err != nil {
				return reconreport.Report{}, fmt.Errorf("bad date %q", p.s)
			}
			*p.t = t
		}
	}
	return reconrun.Build(r)
}

func write(rep reconreport.Report, out string) error { return reconrun.Write(rep, out) }

func summary(rep reconreport.Report, out string) {
	if r := rep.Recon; r != nil {
		fmt.Printf("%d orders, %s to %s\n", r.Orders, r.Period[0], r.Period[1])
		for _, d := range r.Destinations {
			if d.Orders == 0 {
				fmt.Printf("  %-6s nothing compared. %s\n", d.Name, d.Locked)
				continue
			}
			fmt.Printf("  %-6s received %d of %d orders (%.1f%%)  without a purchase %d (%s)  duplicated %d  wrong value %d  unknown ids %d\n",
				d.Name, d.Matched, d.Orders, d.Match.P*100, d.Missing, d.MissingValue, d.Duplicated, d.Mismatched, d.Orphans)
		}
		for _, f := range r.Findings {
			fmt.Printf("  [%s] %s\n", f.Severity, f.Text)
		}
	}
	if a := rep.Anomaly; a != nil {
		fmt.Printf("%d unusual period(s)\n", len(a.Incidents))
		for _, i := range a.Incidents {
			fmt.Printf("  %s..%s  %-28s %-5s %+.0f%%\n", i.Start, i.End, i.Series, i.Direction, i.Change*100)
		}
	}
	fmt.Println("Report:", filepath.Join(out, "report.html"))
}

func cmdReport(args []string) error {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	var in inputs
	in.flags(fs)
	_ = fs.Parse(args)
	rep, err := build(in)
	if err != nil {
		return err
	}
	if err := write(rep, in.out); err != nil {
		return err
	}
	summary(rep, in.out)
	return nil
}

func cmdDemo(args []string) error {
	fs := flag.NewFlagSet("demo", flag.ExitOnError)
	out := fs.String("out", "recon-demo", "output directory (data/ and the report)")
	seed := fs.Uint64("seed", 7, "random seed")
	days := fs.Int("days", 63, "days of data")
	_ = fs.Parse(args)
	d := demo.Generate(*seed, *days)
	dataDir := filepath.Join(*out, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	files := map[string]func(*os.File) error{
		"orders.csv":           func(f *os.File) error { return d.WriteOrdersCSV(f) },
		"ga4_export.jsonl":     func(f *os.File) error { return d.WriteGA4Export(f) },
		"meta_purchases.csv":   func(f *os.File) error { return demo.WriteHitsCSV(f, d.Meta) },
		"ga4_daily_events.csv": func(f *os.File) error { return d.WriteDailyCSV(f) },
	}
	for name, fn := range files {
		f, err := os.Create(filepath.Join(dataDir, name))
		if err != nil {
			return err
		}
		if err := fn(f); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	in := inputs{
		orders:  filepath.Join(dataDir, "orders.csv"),
		tracked: multi{"ga4=" + filepath.Join(dataDir, "ga4_export.jsonl"), "meta=" + filepath.Join(dataDir, "meta_purchases.csv")},
		daily:   filepath.Join(dataDir, "ga4_daily_events.csv"),
		exclude: "cancelled,canceled,voided,refunded,test",
		title:   "Orders and tracking, demo shop",
		ratios:  "purchase/begin_checkout,begin_checkout/add_to_cart,add_to_cart/view_item",
		items:   50,
	}
	rep, err := build(in)
	if err != nil {
		return err
	}
	rep.Notes = []string{"Demo data, generated (seed " + fmt.Sprint(*seed) + "): the orders, purchases and event counts are simulated, with known problems planted, to show what the report finds."}
	if err := write(rep, *out); err != nil {
		return err
	}
	fmt.Println("Sample data written to", dataDir)
	summary(rep, *out)
	return nil
}
