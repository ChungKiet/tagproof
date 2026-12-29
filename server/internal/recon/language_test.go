package recon_test

import (
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/recon"
)

// GA4 writes its reports in the language of the person who downloads them. The shape is the one of a real download, the
// ids are made up.
func TestVietnameseReport(t *testing.T) {
	file := "# ----------------------------------------\r\n# Giao dịch: ID giao dịch\r\n# Tài khoản: Demo\r\n# Thuộc tính: demo\r\n# ----------------------------------------\r\n# \r\n" +
		"# Tất cả người dùng\r\n# Ngày bắt đầu: 20261201\r\n# Ngày kết thúc: 20261202\r\n" +
		"ID giao dịch,Giao dịch mua hàng thương mại điện tử,Doanh thu từ giao dịch mua hàng\r\n7000,1,20\r\n7001,2,42"
	p := purchasesOf(t, file)
	if len(p.List) != 3 || p.List[0].TxnID != "7000" || p.List[0].Value != 20 || p.List[1].Value != 21 {
		t.Fatalf("%+v", p.List)
	}
	if p.Covers.From.Format(time.DateOnly) != "2026-12-01" || p.Covers.To.Format("2006-01-02 15:04") != "2026-12-02 23:59" {
		t.Errorf("covers %v", p.Covers)
	}
	// What is stored of it reads the same.
	var kept strings.Builder
	if _, err := p.Copy(&kept, strings.NewReader(file)); err != nil {
		t.Fatal(err)
	}
	if again := purchasesOf(t, kept.String()); len(again.List) != 3 || again.Covers != p.Covers {
		t.Errorf("stored as\n%s", kept.String())
	}
}

// In a language TagProof does not know, the person chooses the columns, and the dates are still found.
func TestReportInAnotherLanguage(t *testing.T) {
	how := recon.Reading{Columns: map[string]string{"id": "Kennung", "count": "Anzahl", "value": "Umsatz"}}
	read := func(heading string) *recon.Purchases {
		t.Helper()
		p, err := recon.ReadPurchases(strings.NewReader(heading+"Kennung,Anzahl,Umsatz\n7000,2,40\n"), "ga4", how)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := read("# Property: 20250101\n#\n# Beginn: 20261201\n# Ende: 20261202\n")
	if len(p.List) != 2 || p.Covers.From.Format(time.DateOnly) != "2026-12-01" || p.Covers.To.Format(time.DateOnly) != "2026-12-02" {
		t.Errorf("%+v", p)
	}
	for _, heading := range []string{"# Property: 20250101\n", "# Beginn: 20261202\n# Ende: 20261201\n", "# Konto: 12345678\n# Property: 87654321\n"} {
		if p := read(heading); !p.Covers.From.IsZero() || !p.Covers.To.IsZero() {
			t.Errorf("%q: covers %v", heading, p.Covers)
		}
	}
}
