package recon

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// What is stored of a file has to say the same as the file, down to the line numbers.
func TestStoredCopySaysTheSame(t *testing.T) {
	hanoi := time.FixedZone("Hanoi", 7*3600)
	files, _ := filepath.Glob("testdata/*/*.csv")
	seen := map[string]int{}
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var kept bytes.Buffer
		name, how := filepath.Base(file), Reading{Zone: hanoi}
		switch {
		case strings.HasPrefix(name, "orders") && strings.HasSuffix(name, ".csv"):
			seen["orders"]++
			was, err := ReadOrders(bytes.NewReader(b), how)
			if err != nil {
				t.Fatal(file, err)
			}
			if _, err := was.Copy(&kept, bytes.NewReader(b)); err != nil {
				t.Fatal(file, err)
			}
			is, err := ReadOrders(&kept, how)
			if err != nil || !reflect.DeepEqual(was.List, is.List) || !reflect.DeepEqual(was.NoID, is.NoID) || was.Lines != is.Lines || !reflect.DeepEqual(was.IDColumns, is.IDColumns) {
				t.Fatalf("%s: the copy differs: %v", file, err)
			}
		case strings.HasSuffix(name, ".csv"):
			seen["purchases"]++
			was, err := ReadPurchases(bytes.NewReader(b), "ga4", how)
			if err != nil {
				t.Fatal(file, err)
			}
			if _, err := was.Copy(&kept, bytes.NewReader(b)); err != nil {
				t.Fatal(file, err)
			}
			is, err := ReadPurchases(&kept, "ga4", how)
			if err != nil || !reflect.DeepEqual(was.List, is.List) || was.Covers != is.Covers || was.Rows != is.Rows {
				t.Fatalf("%s: the copy differs: %v\n%s", file, err, kept.String()[:min(400, kept.Len())])
			}
		}
	}
	if seen["orders"] < 3 || seen["purchases"] < 2 {
		t.Fatalf("too few files looked at: %v", seen)
	}
}

const personal = "Name,Email,Financial Status,Created at,Currency,Subtotal,Total,Lineitem name,Billing Name,Billing Street,Phone,Source,Id\n" +
	"#1001,ann.example@mail.test,paid,2026-12-01 10:00:00 +0700,USD,20.00,25.00,Total,Ann Example,\"1 Long Street\nFloor 2\",+1 555 0100,web,900001\n" +
	"#1002,bob.example@mail.test,paid,2026-12-01 11:00:00 +0700,USD,10.00,15.00,Mug,Bob Example,2 Short Street,+1 555 0101,bob.example@mail.test,900002\n" +
	"#1002,bob.example@mail.test,,,,,,Grand total,,,,,\n"

func TestCopyHasNoPersonalData(t *testing.T) {
	was, err := ReadOrders(strings.NewReader(personal), Reading{})
	if err != nil {
		t.Fatal(err)
	}
	var kept bytes.Buffer
	emails, err := was.Copy(&kept, strings.NewReader(personal))
	if err != nil || emails == 0 {
		t.Fatalf("the address in the column Source was not left out: %d %v", emails, err)
	}
	for _, secret := range []string{"example", "@", "Street", "555", "Floor", "Mug"} {
		if strings.Contains(strings.ToLower(kept.String()), strings.ToLower(secret)) {
			t.Errorf("the copy holds %q:\n%s", secret, kept.String())
		}
	}
	is, err := ReadOrders(&kept, Reading{})
	if err != nil {
		t.Fatal(err)
	}
	// A product called Total is not the total of the file. The second order starts on line 4: an address has two lines.
	if len(is.List) != 2 || is.Lines != 3 || is.List[1].Line != 4 || is.List[0].Revenue != 25 {
		t.Fatalf("copy: %+v", is.List)
	}

	line := `{"event_date":"20261201","event_timestamp":"1764558000000000","event_name":"purchase","user_pseudo_id":"visitor-7","geo":{"city":"Hanoi"},"event_params":[{"key":"page_location","value":{"string_value":"https://x.test/?email=ann@mail.test"}},{"key":"transaction_id","value":{"string_value":"900001"}},{"key":"value","value":{"double_value":20}},{"key":"currency","value":{"string_value":"USD"}}]}` + "\n" +
		`{"event_date":"20261201","event_timestamp":"1764558000000000","event_name":"page_view","user_pseudo_id":"visitor-7","event_params":[{"key":"value","value":{"string_value":"private"}}]}` + "\n" +
		`{"event_date":"20261201","event_timestamp":"1764558000000000","event_name":"purchase","ecommerce":{"transaction_id":"ann@mail.test","purchase_revenue":5}}` + "\n"
	kept.Reset()
	emails, err = CopyExport(&kept, strings.NewReader(line))
	if err != nil || emails != 1 {
		t.Fatalf("export: %d %v", emails, err)
	}
	for _, secret := range []string{"visitor", "Hanoi", "@", "page_location", "private"} {
		if strings.Contains(kept.String(), secret) {
			t.Errorf("the copy holds %q:\n%s", secret, kept.String())
		}
	}
	p, daily, err := LoadGA4Export(&kept)
	if err != nil || len(p.List) != 2 || p.List[0].RawTxnID != "900001" || p.List[0].Value != 20 || p.List[0].Currency != "USD" || p.List[1].RawTxnID != "" || daily["page_view"]["2026-12-01"] != 1 {
		t.Fatalf("copy of the export: %+v %v %v", p, daily, err)
	}
}

func TestChosenColumns(t *testing.T) {
	const file = "No.,Bought,Net,Paid,total\nA-1,2026-12-01,10,12,99\nA-2,2026-12-02,20,24,99\n"
	look, err := LookAt(strings.NewReader(file), false, nil)
	if err != nil || len(look.Header) != 5 || look.Columns["revenue"] != "total" || look.Columns["id"] != "" {
		t.Fatalf("look: %+v %v", look, err)
	}
	how := Reading{Columns: map[string]string{"id": "No.", "created": "Bought", "goods": "Net", "revenue": "Paid"}}
	o, err := ReadOrders(strings.NewReader(file), how)
	if err != nil || len(o.List) != 2 || o.List[1].Revenue != 24 || o.List[1].Goods != 20 || o.List[1].RawID != "A-2" {
		t.Fatalf("orders: %+v %v", o, err)
	}
	if got := strings.Join(o.Kept(), "|"); got != "No.|Bought|Net|Paid" {
		t.Fatalf("kept %s", got)
	}
	// A later file without a chosen column is refused, and not read some other way.
	if _, err := ReadOrders(strings.NewReader("No.,Bought,Net,total\nA-1,2026-12-01,10,12\n"), how); err == nil || !strings.Contains(err.Error(), `"Paid" is not in the file`) {
		t.Fatalf("a file without the chosen column: %v", err)
	}
	// "None" holds against a name that looks right.
	p, err := ReadPurchases(strings.NewReader("order_id,value,time\n1,5,2026-12-01\n"), "meta", Reading{Columns: map[string]string{"id": ""}})
	if err != nil || !p.NoIDs {
		t.Fatalf("a file whose id column was taken away: %+v %v", p, err)
	}
	if _, err := LookAt(strings.NewReader("just some text\nand more\n"), false, nil); err == nil {
		t.Fatal("a text is no table")
	}
}

// GA4 cuts a report off or puts rows together when there are too many. Orders would look missing.
func TestIncompleteReportIsRefused(t *testing.T) {
	if _, err := ReadPurchases(strings.NewReader("Transaction ID,Ecommerce purchases,Purchase revenue\n1,1,5\n(other),200,900\n"), "ga4", Reading{}); err == nil || !strings.Contains(err.Error(), "shorter period") {
		t.Fatalf("(other): %v", err)
	}
	var b strings.Builder
	b.WriteString("Transaction ID,Ecommerce purchases,Purchase revenue\n")
	for i := range reportRows {
		fmt.Fprintf(&b, "%d,1,5\n", i+1)
	}
	if _, err := ReadPurchases(strings.NewReader(b.String()), "ga4", Reading{}); err == nil || !strings.Contains(err.Error(), "shorter period") {
		t.Fatalf("a full file: %v", err)
	}
}
