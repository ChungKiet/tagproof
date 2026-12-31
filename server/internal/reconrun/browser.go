package reconrun

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"tagproof/server/internal/recon"
)

// Only the purchase identity, timestamp, amount and currency cross the boundary.
// Do not copy page URLs, consent cookies, form values or raw request bodies.
func readBrowser(name string, how recon.Reading) (*recon.Purchases, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadBrowser(f, name, how)
}

// ReadBrowser uses the filename only to choose the parser.
func ReadBrowser(f io.Reader, name string, how recon.Reading) (*recon.Purchases, error) {
	const maxBytes = 32 << 20
	buf, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || len(buf) > maxBytes {
		return nil, errors.New("cannot read browser evidence (limit 32 MiB)")
	}
	if !strings.EqualFold(filepath.Ext(name), ".json") {
		// A narrow format prevents accidentally counting unrelated events or aggregated rows.
		r := csv.NewReader(bytes.NewReader(buf))
		header, err := r.Read()
		if err != nil || len(header) != 4 || strings.TrimPrefix(strings.Join(header, ","), "\ufeff") != "transaction_id,value,currency,timestamp" {
			return nil, errors.New("browser purchase CSV requires transaction_id,value,currency,timestamp in that order")
		}
		return recon.ReadPurchases(bytes.NewReader(buf), "browser", how)
	}
	var scan struct {
		Runs []struct {
			Hits []struct {
				Destination, Event, TrackingID string
				Timestamp                      int64
				Params                         map[string]any
			}
		}
	}
	dec := json.NewDecoder(bytes.NewReader(buf))
	dec.UseNumber()
	if dec.Decode(&scan) != nil || scan.Runs == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("expected a TagProof scan report.json with runs")
	}
	out := &recon.Purchases{}
	streams := map[string]bool{}
	scalar := func(v any) string {
		switch v := v.(type) {
		case string:
			return v
		case json.Number:
			return v.String()
		}
		return ""
	}
	for _, run := range scan.Runs {
		for _, hit := range run.Hits {
			if hit.Destination != "ga4" || hit.Event != "purchase" {
				continue
			}
			streams[hit.TrackingID] = true
			if len(streams) > 1 {
				return nil, errors.New("multiple GA4 streams in capture: supply a purchase CSV for one stream")
			}
			id := scalar(hit.Params["transaction_id"])
			currency := strings.ToUpper(scalar(hit.Params["currency"]))
			h := recon.Hit{RawTxnID: id, TxnID: recon.NormID(id), Currency: currency}
			if hit.Timestamp > 0 {
				h.Time = time.UnixMilli(hit.Timestamp)
				h.Precision = recon.Exact
			}
			if n, err := strconv.ParseFloat(scalar(hit.Params["value"]), 64); err == nil && !math.IsInf(n, 0) && !math.IsNaN(n) {
				h.Value = n
				h.HasValue = true
			}
			out.List = append(out.List, h)
		}
	}
	return out, nil
}
