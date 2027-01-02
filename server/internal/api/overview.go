package api

// The guide is a view of the configured sources. A Google identity alone
// supplies neither a property nor permission to read its purchase data.
type sourceStep struct{ Slot, Label, File, Status, Action string }

func connectionGuide(rows []reconSourceRow, conns []connRow, shopApp, googleApp bool) []sourceStep {
	steps := []sourceStep{
		{"orders", "1 · Shopify orders", "orders", "No order source selected", "Use Shopify key"},
		{"tracked-ga4", "2 · GA4 purchases", "GA4", "No GA4 source selected", "Use service account"},
	}
	if shopApp {
		steps[0].Action = "Install Shopify app"
	}
	if googleApp {
		steps[1].Action = "Choose GA4 property"
	}
	for i := range steps {
		s := &steps[i]
		for _, row := range rows {
			if row.Slot != s.Slot {
				continue
			}
			switch {
			case row.Live:
				s.Status = "Waiting for source status"
			case row.File != "":
				s.Status = "File selected"
			case row.HasURL:
				s.Status = "Download URL configured"
			}
		}
		for _, c := range conns {
			if c.Slot != s.Slot || c.State == "unused" {
				continue
			}
			s.Action = "Manage " + s.File
			switch {
			case c.State == "needs_you":
				s.Status = "Check access before comparing"
			case c.State == "loading":
				s.Status = "Loading records"
			case len(c.Missing) > 0:
				s.Status = "Incomplete dates · review gaps"
			case c.State == "waiting":
				s.Status = "Waiting for sync"
				if c.Days > 0 && c.From != "" && c.To != "" {
					s.Status += " · Saved records from " + c.From + " to " + c.To
				}
				if c.DoneAt != nil && !c.DoneAt.IsZero() {
					s.Status += " · Last success " + c.DoneAt.UTC().Format("02 Jan 2006 15:04 UTC")
				}
			case c.State == "working" && c.Days > 0:
				s.Status = "Loaded " + c.From + " to " + c.To
			default:
				s.Status = "Waiting for first complete load"
			}
		}
	}
	return steps
}
