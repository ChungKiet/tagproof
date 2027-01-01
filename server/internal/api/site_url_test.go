package api

import "testing"

// An address copied from a sentence has its full stop at the end.
func TestAddressWithDotAtTheEnd(t *testing.T) {
	for in, want := range map[string]string{
		"shop.example.com":                    "https://shop.example.com",
		"shop.example.com.":                   "https://shop.example.com",
		"https://Shop.example.com./":          "https://shop.example.com/",
		"https://shop.example.com...":         "https://shop.example.com",
		"http://shop.example.com.:8080/a?b=1": "http://shop.example.com:8080/a?b=1",
		"https://shop.example.com/notes.":     "https://shop.example.com/notes.",
	} {
		if got, err := siteURL(in, false); err != nil || got != want {
			t.Errorf("%s: got %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{".", "https://./", "shop.", "localhost.", "http://127.0.0.1.", "http://10.0.0.1./", "http://[::1.]/", "http://[::1]/"} {
		if got, err := siteURL(in, false); err == nil {
			t.Errorf("%s was accepted as %s", in, got)
		}
	}
	if got, err := productURL("https://shop.example.com./products/mug", "https://shop.example.com"); err != nil || got != "https://shop.example.com/products/mug" {
		t.Error(got, err)
	}
}
