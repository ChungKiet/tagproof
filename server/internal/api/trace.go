package api

import (
	"net/http"
	"strings"
	"time"

	"tagproof/server/internal/recon"
	"tagproof/server/internal/reconrun"
)

// A one-off inspection. Never stage uploads, update the project, or put the ID in the URL.
func (s *Server) uiTrace(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	const limit = 16 << 20
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseMultipartForm(limit); err != nil || r.MultipartForm == nil {
		http.Error(w, "Upload the files together, up to 16 MiB.", http.StatusBadRequest)
		return
	}
	defer r.MultipartForm.RemoveAll()
	bad := func(message string) { http.Error(w, message, http.StatusUnprocessableEntity) }
	id := strings.TrimSpace(r.PostForm.Get("order"))
	exported, err := time.Parse("2006-01-02T15:04", r.PostForm.Get("exported"))
	if recon.NormID(id) == "" || len(id) > 128 || err != nil || exported.After(time.Now()) || exported.IsZero() {
		bad("Enter an order ID and the actual GA4 export time in UTC.")
		return
	}
	zone, err := time.LoadLocation(p.Timezone)
	if err != nil {
		bad("Check the project time zone.")
		return
	}
	how := recon.Reading{Zone: zone}
	shop, _, err := r.FormFile("orders")
	if err != nil {
		bad("Choose the store orders CSV.")
		return
	}
	defer shop.Close()
	orders, err := recon.ReadOrders(shop, how)
	if err != nil {
		bad("Check the store CSV headers, dates and amounts.")
		return
	}
	file, _, err := r.FormFile("ga4")
	if err != nil {
		bad("Choose the GA4 transactions CSV.")
		return
	}
	defer file.Close()
	purchases, err := recon.ReadPurchases(file, "ga4", how)
	if err != nil {
		bad("Check the GA4 transactions CSV and the transaction ID column.")
		return
	}
	purchases.MadeAt, purchases.Delay = exported, recon.ReportDelay
	opt := recon.DefaultOptions()
	opt.ExcludeStatuses = strings.Split(reconrun.DefaultExclude, ",")
	opt.Trace = &recon.TraceRequest{ID: id}
	if len(r.MultipartForm.File["browser"]) > 0 {
		f, h, err := r.FormFile("browser")
		if err != nil {
			bad("Cannot open the browser evidence.")
			return
		}
		defer f.Close()
		opt.Trace.Browser, err = reconrun.ReadBrowser(f, h.Filename, how)
		if err != nil {
			bad("Supply a TagProof report.json or a single-stream GA4 purchase CSV with transaction_id,value,currency,timestamp.")
			return
		}
	}
	res := recon.Reconcile(orders, map[string]*recon.Purchases{"ga4": purchases}, []string{"ga4"}, opt)
	d := s.page(r, "Order trace · "+p.Name, "projects")
	d["Project"], d["Trace"] = p, res.Destinations[0].Trace
	s.render(w, "trace", d)
}
