// A simulated Shopify and GA4 on one local port, to try the connect pages without a shop:
//
//	go run ./internal/pull/fakeapi/run -addr 127.0.0.1:4730 -keys <directory>
//	TAGPROOF_TEST_SHOPIFY=http://127.0.0.1:4730 TAGPROOF_TEST_GOOGLE=http://127.0.0.1:4730 tagproof-server ...
//
// It writes the made-up credentials to -keys: shopify.json and ga4-key.json. POST /-/ga4?refuse=1 makes GA4 answer that
// access is gone, refuse=0 gives it back. POST /-/later lets the last purchases arrive and cancels some orders.
//
// To sign in with Google and to install the app, start the server with TAGPROOF_GOOGLE_CLIENT_ID=fake-app,
// TAGPROOF_SHOPIFY_CLIENT_ID=fake-app and fake-app-secret as both secrets. GET /-/open?to=<server> opens the app as the shop
// does, POST /-/remove?to=<server> removes it, and POST /-/hook?to=<server>&topic=customers/redact&orders=1,2 sends what
// Shopify sends.
package main

import (
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"tagproof/server/internal/pull/fakeapi"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:4730", "address")
	keys := flag.String("keys", ".", "directory for the made-up credentials")
	days := flag.Int("days", 45, "days with orders")
	flag.Parse()
	a := fakeapi.New("Asia/Ho_Chi_Minh")
	a.Fill(*days, 12, 9)
	shop, _ := json.Marshal(map[string]string{"account": fakeapi.Shop, "client_id": a.ClientID, "client_secret": a.ClientSecret, "property": fakeapi.Property})
	for name, b := range map[string][]byte{"shopify.json": shop, "ga4-key.json": a.KeyFile} {
		if err := os.WriteFile(filepath.Join(*keys, name), b, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /-/ga4", func(w http.ResponseWriter, r *http.Request) {
		a.Set(func(a *fakeapi.API) {
			a.GA4 = nil
			if r.URL.Query().Get("refuse") == "1" {
				a.GA4 = func(_ int, _ string, w http.ResponseWriter) bool {
					fakeapi.Google(w, 403, "PERMISSION_DENIED", "User does not have sufficient permissions for this property.")
					return true
				}
			}
		})
	})
	mux.HandleFunc("POST /-/later", func(w http.ResponseWriter, r *http.Request) {
		a.Set(func(a *fakeapi.API) {
			now := time.Now()
			for i := range a.Orders {
				o := &a.Orders[i]
				switch age := now.Sub(o.Created); {
				case age < 72*time.Hour:
					o.Purchases = 1
				case i%60 == 7:
					o.Cancelled, o.Updated = true, now
				}
			}
		})
	})
	mux.HandleFunc("GET /-/open", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Query().Get("to")+"/shopify?"+fakeapi.Sign(url.Values{"shop": {fakeapi.Shop}}, time.Now()).Encode(), http.StatusSeeOther)
	})
	send := func(w http.ResponseWriter, r *http.Request, topic string) {
		body := map[string]any{"shop_id": 1, "shop_domain": fakeapi.Shop}
		if ids := r.URL.Query().Get("orders"); ids != "" {
			var list []json.Number
			for _, id := range strings.Split(ids, ",") {
				list = append(list, json.Number(id))
			}
			body["orders_requested"], body["orders_to_redact"], body["data_request"] = list, list, map[string]int{"id": 9999}
			body["customer"] = map[string]any{"id": 1, "email": "somebody@example.com"}
		}
		resp, err := http.DefaultClient.Do(fakeapi.Hook(r.URL.Query().Get("to"), topic, rand.Text(), time.Now(), body))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
	}
	mux.HandleFunc("POST /-/remove", func(w http.ResponseWriter, r *http.Request) { a.Uninstall(); send(w, r, "app/uninstalled") })
	mux.HandleFunc("POST /-/hook", func(w http.ResponseWriter, r *http.Request) { send(w, r, r.URL.Query().Get("topic")) })
	mux.Handle("/", a)
	fmt.Println("simulated Shopify and GA4 on http://" + *addr)
	fmt.Fprintln(os.Stderr, http.ListenAndServe(*addr, mux))
	os.Exit(1)
}
