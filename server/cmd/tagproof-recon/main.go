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
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"tagproof/server/internal/anomaly"
	"tagproof/server/internal/recon"
	"tagproof/server/internal/recon/demo"
	"tagproof/server/internal/reconreport"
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
	orders  string
	tracked multi
	daily   string
	exclude string
	from    string
	to      string
	title   string
	out     string
	ratios  string
}

func (in *inputs) flags(fs *flag.FlagSet) {
	fs.StringVar(&in.orders, "orders", "", "orders CSV (Shopify/WooCommerce export or any CSV with order id, date, total)")
	fs.Var(&in.tracked, "tracked", "name=file with the purchases a tool recorded; repeatable. .jsonl/.json = GA4 BigQuery export, otherwise CSV (transaction_id, value, currency, timestamp)")
	fs.StringVar(&in.daily, "daily", "", "daily event counts CSV (date, event, count); default: derived from a GA4 export")
	fs.StringVar(&in.exclude, "exclude-status", "cancelled,canceled,voided,refunded,test", "order statuses to leave out")
	fs.StringVar(&in.from, "from", "", "only orders on or after this date (YYYY-MM-DD)")
	fs.StringVar(&in.to, "to", "", "only orders before this date (YYYY-MM-DD)")
	fs.StringVar(&in.title, "title", "Tracking reconciliation", "report title")
	fs.StringVar(&in.out, "out", "recon-report", "output directory")
	fs.StringVar(&in.ratios, "ratios", "purchase/begin_checkout,begin_checkout/add_to_cart,add_to_cart/view_item", "funnel ratios to watch")
}

func open(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func build(in inputs) (reconreport.Report, error) {
	rep := reconreport.Report{Title: in.title, Generated: time.Now()}
	if in.orders == "" && in.daily == "" && len(in.tracked) == 0 {
		return rep, errors.New("give --orders with --tracked, and/or --daily")
	}
	hits := map[string][]recon.Hit{}
	var names []string
	var daily recon.DailyCounts
	for _, t := range in.tracked {
		name, file, ok := strings.Cut(t, "=")
		if !ok || name == "" || file == "" {
			return rep, fmt.Errorf("--tracked must be name=file, got %q", t)
		}
		f, err := open(file)
		if err != nil {
			return rep, err
		}
		ext := strings.ToLower(filepath.Ext(file))
		var hs []recon.Hit
		if ext == ".jsonl" || ext == ".json" || ext == ".ndjson" {
			var d recon.DailyCounts
			hs, d, err = recon.LoadGA4Export(f)
			if daily == nil {
				daily = d
			}
		} else {
			hs, err = recon.LoadHitsCSV(f, name)
		}
		f.Close()
		if err != nil {
			return rep, fmt.Errorf("%s: %w", file, err)
		}
		for i := range hs {
			hs[i].Destination = name
		}
		hits[name] = hs
		names = append(names, name)
	}
	if in.orders != "" {
		if len(names) == 0 {
			return rep, errors.New("--orders needs at least one --tracked file to compare with")
		}
		f, err := open(in.orders)
		if err != nil {
			return rep, err
		}
		orders, err := recon.LoadOrders(f)
		f.Close()
		if err != nil {
			return rep, fmt.Errorf("%s: %w", in.orders, err)
		}
		opt := recon.DefaultOptions()
		opt.ExcludeStatuses = strings.Split(in.exclude, ",")
		for _, p := range []struct {
			s string
			t *time.Time
		}{{in.from, &opt.From}, {in.to, &opt.To}} {
			if p.s != "" {
				t, err := time.Parse(time.DateOnly, p.s)
				if err != nil {
					return rep, fmt.Errorf("bad date %q", p.s)
				}
				*p.t = t
			}
		}
		res := recon.Reconcile(orders, hits, names, opt)
		rep.Recon = &res
	}
	if in.daily != "" {
		f, err := open(in.daily)
		if err != nil {
			return rep, err
		}
		daily, err = recon.LoadDailyCSV(f)
		f.Close()
		if err != nil {
			return rep, fmt.Errorf("%s: %w", in.daily, err)
		}
	}
	if daily != nil {
		var ratios [][2]string
		for _, r := range strings.Split(in.ratios, ",") {
			if a, b, ok := strings.Cut(strings.TrimSpace(r), "/"); ok {
				ratios = append(ratios, [2]string{strings.TrimSpace(a), strings.TrimSpace(b)})
			}
		}
		res := anomaly.Detect(daily, ratios, anomaly.DefaultOptions())
		rep.Anomaly = &res
	}
	return rep, nil
}

func write(rep reconreport.Report, out string) error {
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

func summary(rep reconreport.Report, out string) {
	if r := rep.Recon; r != nil {
		fmt.Printf("%d orders, %s to %s\n", r.Orders, r.Period[0], r.Period[1])
		for _, d := range r.Destinations {
			fmt.Printf("  %-6s received %5.1f%%  missing %s  duplicated %d  wrong value %d  unknown ids %d\n",
				d.Name, d.Match.P*100, recon.Money(d.MissingRevenue), d.Duplicated, d.Mismatched, d.Orphans)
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
		title:   "Tracking reconciliation · demo shop",
		ratios:  "purchase/begin_checkout,begin_checkout/add_to_cart,add_to_cart/view_item",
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
