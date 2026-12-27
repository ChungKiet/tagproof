package pull

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"tagproof/server/internal/recon"
	"tagproof/server/internal/store"
	"tagproof/server/internal/tidy"
	"tagproof/server/internal/vault"
)

// Shops keeps the keys of the shops in which the app of this server is installed, and does what Shopify asks for when
// somebody removes it or a customer wants to be forgotten.
type Shops struct {
	Store   *store.Store
	Vault   *vault.Vault
	App     *ShopifyApp
	DataDir string
	Log     *slog.Logger
	Now     func() time.Time
	// Tell writes to the owners of a workspace; nil: only the pages show it.
	Tell func(ctx context.Context, workspace int64, text string)

	locks sync.Map // one per shop: a key is renewed once, not by every load at the same time
}

// The topics an app has to answer, and the one that says that it was removed.
const (
	TopicRemoved = "app/uninstalled"
	TopicAsk     = "customers/data_request"
	TopicForget  = "customers/redact"
	TopicShop    = "shop/redact"
)

// LeftFor is how long what was loaded stays after the app was removed, if Shopify does not ask for it before (it does
// after 48 hours). Shopify wants it gone after 30 days.
const LeftFor = 28 * 24 * time.Hour

func (k *Shops) now() time.Time {
	if k.Now != nil {
		return k.Now()
	}
	return time.Now()
}

func shopOwner(shop string) string { return "shop/" + shop }

// Save keeps the key of a shop in which the app was installed just now.
func (k *Shops) Save(ctx context.Context, shop string, key ShopKey, at time.Time) error {
	b, err := json.Marshal(key)
	if err != nil {
		return err
	}
	return k.Store.SaveShop(ctx, shop, k.Vault.Seal(b, shopOwner(shop)), at)
}

func (k *Shops) lock(shop string) func() {
	m, _ := k.locks.LoadOrStore(shop, &sync.Mutex{})
	m.(*sync.Mutex).Lock()
	return m.(*sync.Mutex).Unlock
}

// Token gives the key of a shop to a connection of the workspace it belongs to, renewed if it ends soon or is the one
// that was refused. It is an Installed.
func (k *Shops) Token(ctx context.Context, shop string, workspace int64, refused string) (string, []string, error) {
	defer k.lock(shop)()
	x, err := k.Store.GetShop(ctx, shop)
	if errors.Is(err, store.ErrNotFound) || err == nil && (x.GoneAt != nil || x.Workspace != workspace) {
		return "", nil, &Fault{Kind: Refused, Text: AppGone, Ended: true}
	}
	if err != nil {
		return "", nil, err
	}
	b, err := k.Vault.Open(x.Secret, shopOwner(shop))
	var key ShopKey
	if err != nil || json.Unmarshal(b, &key) != nil {
		return "", nil, fault(Refused, "The stored key cannot be read, because the key file of this server is another one. Install the app again.")
	}
	soon := !key.Until.IsZero() && k.now().Add(5*time.Minute).After(key.Until)
	if !soon && key.Access != refused {
		return key.Access, key.Scopes, nil
	}
	if key.Refresh == "" {
		return "", nil, k.ended(ctx, shop, x.InstalledAt)
	}
	next, err := k.App.Renew(ctx, shop, key)
	if f, ok := kindOf(err); ok && f.Ended {
		return "", nil, k.ended(ctx, shop, x.InstalledAt)
	}
	if err != nil {
		return "", nil, err
	}
	if b, err = json.Marshal(next); err != nil {
		return "", nil, err
	}
	// Stored before it is used: the long key changed too, and the old one ends when the new one is used.
	mine, err := k.Store.RenewShop(context.WithoutCancel(ctx), x, k.Vault.Seal(b, shopOwner(shop)))
	if err != nil {
		return "", nil, err
	}
	if !mine {
		return "", nil, &Fault{Kind: Refused, Text: AppGone, Ended: true}
	}
	return next.Access, next.Scopes, nil
}

// ended notes that a key opens nothing any more, also when Shopify did not say that the app was removed.
func (k *Shops) ended(ctx context.Context, shop string, installed time.Time) error {
	if _, err := k.removed(context.WithoutCancel(ctx), shop, later(k.now(), installed), AppGone); err != nil {
		return err
	}
	return &Fault{Kind: Refused, Text: AppGone, Ended: true}
}

// removed ends the use of a shop and tells its owners, once.
func (k *Shops) removed(ctx context.Context, shop string, at time.Time, why string) (bool, error) {
	projects, err := k.Store.ShopProjects(ctx, shop)
	if err != nil {
		return false, err
	}
	if first, err := k.Store.EndShop(ctx, shop, at, why); err != nil || !first {
		return false, err
	}
	k.note(ctx, projects, "the app has no access to the shop "+shop+" any more")
	k.tell(ctx, projects, fmt.Sprintf("The TagProof app has no access to the shop %s any more. Its orders are not loaded. Install the app again to go on; otherwise the orders and the comparisons made with them are deleted, within 28 days.", shop))
	return true, nil
}

func (k *Shops) note(ctx context.Context, projects []store.Project, what string) {
	for _, p := range projects {
		if err := k.Store.Note(ctx, p.WorkspaceID, p.ID, 0, "Shopify", what); err != nil {
			k.Log.Warn("history", "err", err)
		}
	}
}

func (k *Shops) tell(ctx context.Context, projects []store.Project, text string) {
	told := map[int64]bool{}
	for _, p := range projects {
		if k.Tell != nil && !told[p.WorkspaceID] {
			told[p.WorkspaceID] = true
			k.Tell(ctx, p.WorkspaceID, text)
		}
	}
}

// idle is how long a key may go unused, as in a paused project. The long key ends after 90 days.
const idle = 30 * 24 * time.Hour

// refresh renews the keys nobody asked for in a while.
func (k *Shops) refresh(ctx context.Context) error {
	list, err := k.Store.ShopsInUse(ctx)
	if err != nil {
		return err
	}
	for _, shop := range list {
		x, err := k.Store.GetShop(ctx, shop)
		if err != nil {
			continue
		}
		var key ShopKey
		b, err := k.Vault.Open(x.Secret, shopOwner(shop))
		if err != nil || json.Unmarshal(b, &key) != nil || key.Until.IsZero() || k.now().Sub(key.Until) < idle {
			continue
		}
		if _, _, err := k.Token(ctx, shop, x.Workspace, ""); err != nil {
			k.Log.Warn("a key was not renewed", "shop", shop, "err", err)
		}
	}
	return nil
}

// Loop works on what Shopify sent, and once an hour looks for shops whose time is over.
func (k *Shops) Loop(ctx context.Context) {
	var swept time.Time
	for ctx.Err() == nil {
		if err := k.Work(ctx); err != nil && ctx.Err() == nil {
			k.Log.Error("a request of Shopify", "err", err)
		}
		if now := k.now(); now.Sub(swept) >= time.Hour {
			swept = now
			if err := k.Sweep(ctx, now); err != nil && ctx.Err() == nil {
				k.Log.Error("shops that removed the app", "err", err)
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
}

// Sweep deletes what is left of shops that removed the app long ago.
func (k *Shops) Sweep(ctx context.Context, now time.Time) error {
	gone, err := k.Store.ShopsGone(ctx, now.Add(-LeftFor))
	for _, shop := range gone {
		err = errors.Join(err, k.forgetShop(ctx, shop, 0))
	}
	return errors.Join(err, k.refresh(ctx), k.Store.TidyShops(ctx, now))
}

// errLater leaves an event for the next round: something reads or writes the same data now.
var errLater = errors.New("later")

// Work does everything that waits.
func (k *Shops) Work(ctx context.Context) error {
	list, err := k.Store.NextShopEvents(ctx)
	if err != nil {
		return err
	}
	var all error
	for _, e := range list {
		answer, err := k.work(ctx, &e)
		if errors.Is(err, errLater) {
			continue
		}
		if err == nil {
			err = k.Store.EndShopEvent(ctx, e.ID, answer)
		}
		if err != nil {
			all = errors.Join(all, fmt.Errorf("%s of %s: %w", e.Topic, e.Shop, err))
		}
	}
	return all
}

func (k *Shops) work(ctx context.Context, e *store.ShopEvent) (answer string, err error) {
	projects, err := k.Store.ShopProjects(ctx, e.Shop)
	if err != nil {
		return "", err
	}
	switch e.Topic {
	case TopicRemoved:
		first, err := k.removed(ctx, e.Shop, e.SentAt, "The app was removed from the shop. Install it again to go on. Otherwise what was loaded is deleted soon.")
		if err == nil && !first {
			answer = "known, or installed again since"
		}
		return answer, err
	case TopicAsk:
		found, err := k.find(ctx, e)
		if err != nil {
			return "", err
		}
		answer = "TagProof holds nothing about this customer."
		if len(found) > 0 {
			var names []string
			for _, o := range found {
				names = append(names, o.OtherIDs[0])
			}
			answer = fmt.Sprintf("TagProof holds %d of the orders this customer asks about: %s. Of each it has the numbers, time, amounts, currency, status, payment method and sales channel, and no name, address, email or phone.", len(names), strings.Join(names, ", "))
		}
		k.note(ctx, projects, "a customer of the shop asked what is stored about them")
		k.tell(ctx, projects, fmt.Sprintf("Shopify passes on a request: a customer of %s wants to know what is stored about them (request %s).\n\n%s\n\nPlease pass this on to the customer within 30 days of the request.", e.Shop, e.Request, answer))
		return answer, nil
	case TopicForget:
		n, err := k.forgetOrders(ctx, e, projects)
		if err != nil {
			return "", err
		}
		if n > 0 {
			k.note(ctx, projects, fmt.Sprintf("deleted %d orders of a customer who wants to be forgotten, and the comparisons with them", n))
		}
		return fmt.Sprintf("%d orders deleted", n), nil
	case TopicShop:
		keep := int64(0)
		if x, err := k.Store.GetShop(ctx, e.Shop); err == nil && x.GoneAt == nil { // it was installed again: what it is used for now stays
			if keep = x.Workspace; keep == 0 {
				keep = -1
			}
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
		return "", k.forgetShop(ctx, e.Shop, keep)
	}
	return "", nil
}

func (k *Shops) forgetShop(ctx context.Context, shop string, keep int64) error {
	projects, err := k.Store.ShopProjects(ctx, shop)
	if err != nil {
		return err
	}
	lost, err := k.Store.ForgetShop(ctx, shop, keep)
	if err != nil {
		return err
	}
	for _, p := range projects {
		if slices.Contains(lost, p.ID) {
			if err := k.Store.Note(ctx, p.WorkspaceID, p.ID, 0, "Shopify", "deleted the orders of the shop "+shop+" and the comparisons with them, because the app was removed"); err != nil {
				k.Log.Warn("history", "err", err)
			}
		}
	}
	_, err = tidy.Files(ctx, k.Store, k.DataDir)
	return err
}

// Claim gives a shop to a workspace. What another one had of it goes: the shop took the app away from there.
func (k *Shops) Claim(ctx context.Context, shop string, workspace int64) error {
	if err := k.Store.ClaimShop(ctx, shop, workspace); err != nil {
		return err
	}
	return k.forgetShop(ctx, shop, workspace)
}

// find gives the orders of an event that are stored.
func (k *Shops) find(ctx context.Context, e *store.ShopEvent) (found []recon.Order, err error) {
	conns, err := k.Store.ShopConnections(ctx, e.Shop)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for i := range conns {
		o, err := Orders(ctx, k.Store, &conns[i])
		if errors.Is(err, ErrNothing) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, x := range o.List {
			if slices.Contains(e.Orders, x.RawID) && !seen[x.RawID] {
				seen[x.RawID] = true
				found = append(found, x)
			}
		}
	}
	return found, nil
}

func (k *Shops) forgetOrders(ctx context.Context, e *store.ShopEvent, projects []store.Project) (int, error) {
	if len(e.Orders) == 0 || len(projects) == 0 {
		return 0, nil
	}
	var conns []store.Connection
	runs, linked := map[int64][]int64{}, map[int64]bool{}
	for _, p := range projects {
		list, err := k.Store.Connections(ctx, p.ID)
		if err != nil {
			return 0, err
		}
		for _, c := range list {
			if c.RunningAt != nil {
				return 0, errLater
			}
			linked[p.ID] = linked[p.ID] || c.Via == store.ViaInstall && c.Account == e.Shop
		}
		conns = append(conns, list...)
		all, err := k.Store.ListReconRuns(ctx, p.ID, 1_000_000)
		if err != nil {
			return 0, err
		}
		for _, r := range all {
			switch r.Status {
			case store.ReconRunning:
				return 0, errLater
			case store.ReconDone, store.ReconError:
				runs[p.ID] = append(runs[p.ID], r.ID)
			}
		}
	}
	found, err := k.find(ctx, e)
	if err != nil {
		return 0, err
	}
	var marks []string
	for _, id := range e.Orders {
		marks = append(marks, k.Vault.Mark(recon.NormID(id)))
	}
	for _, o := range found { // GA4 may know it under another of its numbers
		for _, id := range o.OtherIDs {
			if id != "" {
				marks = append(marks, k.Vault.Mark(recon.NormID(id)))
			}
		}
	}
	// First what must not come back, then what is there: a load that begins now leaves them out already.
	if err := k.Store.ForgetOrders(ctx, e.Shop, marks); err != nil {
		return 0, err
	}
	// Reports show only the end of a number, so which of them an order is in cannot be told, and of a project that is no
	// longer connected not even whether it had the order. All of them go; a new comparison is quick.
	for _, p := range projects {
		if len(runs[p.ID]) == 0 || len(found) == 0 && linked[p.ID] {
			continue
		}
		for _, id := range runs[p.ID] {
			if err := k.Store.DropReconRun(ctx, id); err != nil {
				return 0, err
			}
		}
		if !linked[p.ID] {
			continue
		}
		if _, _, err := k.Store.EnqueueRecon(ctx, p.ID, "schedule"); err != nil {
			return 0, err
		}
	}
	for i := range conns {
		if err := k.takeOut(ctx, &conns[i]); err != nil {
			return 0, err
		}
	}
	if _, err := tidy.Files(ctx, k.Store, k.DataDir); err != nil {
		return 0, err
	}
	return len(found), k.Store.Emptied(ctx)
}

// takeOut removes the forgotten orders from the days of a connection.
func (k *Shops) takeOut(ctx context.Context, c *store.Connection) error {
	marks, err := k.Store.ForgottenIn(ctx, c.ProjectID)
	if err != nil {
		return err
	}
	days, err := k.Store.SourceDays(ctx, c.ID, true)
	if err != nil {
		return err
	}
	for _, d := range days {
		pages, err := unpack(d.Pages)
		if err != nil {
			return err
		}
		n, err := without(c.Kind, pages, k.Vault, marks)
		if err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		packed, err := pack(pages)
		if err != nil {
			return err
		}
		if err := k.Store.ReplacePages(ctx, c.ID, d.Day, max(0, d.Count-n), packed); err != nil {
			return err
		}
	}
	return nil
}

// without takes the marked orders, or their purchases, out of the pages of a day.
func without(kind string, pages [][]byte, v *vault.Vault, marks map[string]bool) (taken int, err error) {
	if len(marks) == 0 {
		return 0, nil
	}
	hit := func(ids ...any) bool {
		return slices.ContainsFunc(ids, func(id any) bool {
			s, ok := id.(string)
			return ok && s != "" && marks[v.Mark(recon.NormID(s))]
		})
	}
	list, purchases := make([]map[string]any, len(pages)), 0
	for i, b := range pages {
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber() // amounts stay as they were written
		if err := dec.Decode(&list[i]); err != nil {
			return 0, err
		}
		if kind == store.KindShopify {
			data, _ := list[i]["data"].(map[string]any)
			orders, _ := data["orders"].(map[string]any)
			nodes, _ := orders["nodes"].([]any)
			kept := slices.DeleteFunc(nodes, func(n any) bool {
				o, _ := n.(map[string]any)
				return hit(o["legacyResourceId"], o["name"], o["confirmationNumber"])
			})
			if len(kept) < len(nodes) {
				taken += len(nodes) - len(kept)
				orders["nodes"] = kept
			}
			continue
		}
		heads, _ := list[i]["dimensionHeaders"].([]any)
		at := slices.IndexFunc(heads, func(h any) bool { m, _ := h.(map[string]any); return m["name"] == "transactionId" })
		rows, _ := list[i]["rows"].([]any)
		kept := slices.DeleteFunc(rows, func(r any) bool {
			m, _ := r.(map[string]any)
			values, _ := m["dimensionValues"].([]any)
			if at < 0 || at >= len(values) {
				return false
			}
			one, _ := values[at].(map[string]any)
			return hit(one["value"])
		})
		if len(kept) < len(rows) {
			purchases += len(rows) - len(kept)
			list[i]["rows"] = kept
		}
	}
	if taken+purchases == 0 {
		return 0, nil
	}
	for i := range pages {
		if n, ok := list[i]["rowCount"].(json.Number); ok && purchases > 0 { // every page names the number of all rows
			total, err := n.Int64()
			if err != nil {
				return 0, err
			}
			list[i]["rowCount"] = total - int64(purchases)
		}
		if pages[i], err = json.Marshal(list[i]); err != nil {
			return 0, err
		}
	}
	return taken + purchases, nil
}
