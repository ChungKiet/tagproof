package reconsvc_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tagproof/server/internal/reconrun"
	"tagproof/server/internal/reconsvc"
	"tagproof/server/internal/store"
)

// A run on what is stored gives the same report as one on the files that were uploaded.
func TestSameReportFromWhatIsKept(t *testing.T) {
	dir := t.TempDir()
	orders, ga4, meta := demoFiles(t, dir, 63)
	p := &store.Project{Name: "Shop", Timezone: "Asia/Ho_Chi_Minh"}
	keep := func(file, role, tool string, count int) string {
		src := store.ReconSource{Role: role, Name: tool}
		to := filepath.Join(dir, "kept-"+filepath.Base(file))
		if _, err := reconsvc.Keep(file, to, &src, p); err != nil {
			t.Fatal(file, err)
		}
		if src.Count < count || src.Days[0] == "" || src.Days[0] >= src.Days[1] || src.Locked {
			t.Fatalf("%s: %+v", file, src)
		}
		return to
	}
	report := func(orders, ga4, meta string) string {
		rep, err := reconrun.Build(reconrun.Inputs{Orders: orders, Tracked: []reconrun.Tracked{{Name: "ga4", File: ga4}, {Name: "meta", File: meta}}})
		if err != nil {
			t.Fatal(err)
		}
		rep.Title, rep.Generated = "", rep.Generated.Truncate(1)
		b, _ := json.Marshal(struct{ A, B any }{rep.Recon, rep.Anomaly})
		return string(b)
	}
	was := report(orders, ga4, meta)
	is := report(keep(orders, "orders", "", 1000), keep(ga4, "tracked", "ga4", 1000), keep(meta, "tracked", "meta", 1000))
	if was != is {
		t.Fatalf("the reports differ:\n%.600s\n%.600s", was, is)
	}
}

func TestReadSaysWhatIsWrong(t *testing.T) {
	dir := t.TempDir()
	p := &store.Project{}
	orders, ga4 := store.ReconSource{Role: "orders"}, store.ReconSource{Role: "tracked", Name: "ga4"}
	for name, x := range map[string]struct {
		src        store.ReconSource
		body, want string
	}{
		"a.csv":   {orders, "order_id,created_at,total\n", "no rows"},
		"b.csv":   {orders, "order_id,created_at\n1,2026-12-01\n", "no revenue column"},
		"c.csv":   {orders, "order_id,created_at,total\n1,yesterday,5\n", "line 2"},
		"d.csv":   {orders, "order_id,created_at,total\nann@mail.test,2026-12-01,5\n", "email addresses"},
		"e.jsonl": {ga4, "[{\"event_name\":\"purchase\"}]", "newline-delimited"},
		"f.jsonl": {ga4, "{\"hello\":1}\n", "is it the GA4 export"},
		"g.csv":   {ga4, "Transaction ID,Ecommerce purchases\n", "no rows"},
		"h.csv":   {store.ReconSource{Role: "daily"}, "date,event,count\n", "no rows"},
	} {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(x.body), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := reconsvc.Keep(file, filepath.Join(dir, "kept"), &x.src, p)
		if err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%s: %v, want %q", name, err, x.want)
		}
		if err != nil && strings.Contains(err.Error(), "ann@") {
			t.Errorf("%s repeats the address: %v", name, err)
		}
	}
	// Two days of counts, and the days of a GA4 report are in its heading.
	file := filepath.Join(dir, "i.csv")
	os.WriteFile(file, []byte("# Start date: 20261201\n# End date: 20261207\nTransaction ID,Ecommerce purchases,Purchase revenue\n1,1,5\n"), 0o600)
	src := ga4
	if f, err := reconsvc.Keep(file, filepath.Join(dir, "kept"), &src, p); err != nil || src.Days != [2]string{"2026-12-01", "2026-12-07"} || !f.NoZone {
		t.Fatalf("report: %+v %v", src, err)
	}
}
