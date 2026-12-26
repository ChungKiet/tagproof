// tagproof-server runs TagProof scans continuously: scheduled and deploy-triggered scans,
// scan history with diffs, webhook alerts, a JSON API and a small web UI.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/api"
	"tagproof/server/internal/auditsvc"
	"tagproof/server/internal/deliver"
	"tagproof/server/internal/health"
	"tagproof/server/internal/ingest"
	"tagproof/server/internal/pull"
	"tagproof/server/internal/reconsvc"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/schedule"
	"tagproof/server/internal/store"
	"tagproof/server/internal/tidy"
	"tagproof/server/internal/vault"
	"tagproof/server/internal/watch"
	"tagproof/server/internal/worker"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// envInt is -1 for something that is no number, which the server refuses: a mistyped limit must not mean "for ever".
func envInt(key string) int {
	v := os.Getenv(key)
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return -1
	}
	return n
}

// version is set at build time: go build -ldflags "-X main.version=1.2.3".
var version = "0.1.0-dev"

func main() {
	if known, err := dataCommand(context.Background(), os.Args[1:], os.Stdout); known {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	addr := flag.String("addr", env("TAGPROOF_ADDR", "127.0.0.1:8080"), "listen address")
	dataDir := flag.String("data", env("TAGPROOF_DATA", "tagproof-data"), "directory for the database and reports")
	cli := flag.String("cli", env("TAGPROOF_CLI", filepath.Join("..", "dist", "cli.js")), "path to the TagProof CLI (dist/cli.js)")
	node := flag.String("node", env("TAGPROOF_NODE", "node"), "node binary")
	workers := flag.Int("workers", 1, "scans to run in parallel (each opens real browsers)")
	timeout := flag.Duration("scan-timeout", 15*time.Minute, "maximum duration of one scan")
	reconPrivate := flag.Bool("recon-allow-private", false, "let reconciliation sources be downloaded from private / loopback addresses (an internal export server)")
	publicURL := flag.String("public-url", env("TAGPROOF_PUBLIC_URL", ""), "external URL of this server, used in alert links and deploy URLs")
	keepDays := flag.Int("keep-days", envInt("TAGPROOF_KEEP_DAYS"), "delete results and uploaded order files after this many days (0: keep them until they are deleted by hand)")
	var ao auditOptions
	flag.IntVar(&ao.workers, "audit-workers", 1, "site audits to run in parallel (each opens real browsers)")
	flag.BoolVar(&ao.public, "public-audit", os.Getenv("TAGPROOF_PUBLIC_AUDIT") == "1", "let anyone audit a public site at /audit without signing in (5 per visitor and hour)")
	flag.BoolVar(&ao.allowPrivate, "audit-allow-private", false, "let signed-in users audit, scan and watch sites on localhost and private networks (your own staging site)")
	flag.BoolVar(&ao.trustProxy, "trust-proxy", os.Getenv("TAGPROOF_TRUST_PROXY") == "1", "take visitor addresses from X-Forwarded-For; only behind your own reverse proxy")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log, *addr, *dataDir, *cli, *node, *workers, *timeout, strings.TrimRight(*publicURL, "/"), *reconPrivate, *keepDays, ao); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

type auditOptions struct {
	workers                          int
	public, allowPrivate, trustProxy bool
}

func run(log *slog.Logger, addr, dataDir, cli, node string, workers int, timeout time.Duration, publicURL string, reconPrivate bool, keepDays int, ao auditOptions) error {
	if keepDays < 0 {
		return errors.New("-keep-days (TAGPROOF_KEEP_DAYS) must be a number of days, or 0 to keep everything")
	}
	token := os.Getenv("TAGPROOF_API_TOKEN")
	if host, _, err := net.SplitHostPort(addr); err == nil && token == "" {
		if ip := net.ParseIP(host); host == "" || (ip != nil && !ip.IsLoopback()) {
			return errors.New("refusing to listen on a public address without TAGPROOF_API_TOKEN")
		}
	}
	if _, err := os.Stat(cli); err != nil {
		return fmt.Errorf("TagProof CLI not found at %s (run `npm run build` in the repo root, or pass -cli): %w", cli, err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	if publicURL == "" {
		publicURL = "http://" + addr
	}

	if err := closeToNeighbours(); err != nil {
		log.Warn("other processes of this user can read the settings of this server", "err", err)
	}
	release, err := store.Lock(dataDir)
	if err != nil {
		return err
	}
	defer release()
	st, upgraded, err := store.OpenUpgraded(filepath.Join(dataDir, "tagproof.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	if upgraded != nil {
		log.Info("database upgraded", "from", upgraded.From, "to", upgraded.To, "took", upgraded.Took.Round(time.Millisecond), "copy_from_before", upgraded.Backup)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := st.CloseRunLog(ctx); err != nil {
		return err
	}
	if again, failed, err := st.RecoverInterrupted(ctx); err != nil {
		return err
	} else if again+failed > 0 {
		log.Warn("scans interrupted by the last stop", "run_again", again, "ended", failed)
	}
	if n, err := st.RecoverInterruptedRecon(ctx); err != nil {
		return err
	} else if n > 0 {
		log.Warn("marked interrupted reconciliations as error", "count", n)
	}

	if n, err := st.RecoverInterruptedAudits(ctx); err != nil {
		return err
	} else if n > 0 {
		log.Warn("audits interrupted by the last stop: running them again", "count", n)
	}

	if n, err := st.RecoverDeliveries(ctx); err != nil {
		return err
	} else if n > 0 {
		log.Warn("messages that were being sent when the server stopped: sending them again", "count", n)
	}

	mailer, err := alert.MailerFromEnv()
	if err != nil {
		return err
	}
	sender := alert.Sender{Mail: mailer}
	notifyTo := ""
	if raw := os.Getenv("TAGPROOF_NOTIFY"); raw != "" {
		webhook, email, err := api.ParseAlertTo(raw)
		if err == nil && email != "" && mailer == nil {
			err = alert.ErrNoMail
		}
		if err != nil {
			return fmt.Errorf("TAGPROOF_NOTIFY: %w", err)
		}
		if notifyTo = webhook; email != "" {
			notifyTo = alert.MailTarget(email)
		}
	}

	sc := &scanner.CLI{Node: node, Script: cli, Timeout: timeout}
	hub := ingest.NewHub()
	var wg sync.WaitGroup
	for i := range max(1, workers) {
		w := &worker.Worker{Name: fmt.Sprintf("w%d", i+1), Store: st, Scanner: sc, DataDir: dataDir, PublicURL: publicURL, Log: log, Ingest: hub, AllowPrivate: ao.allowPrivate}
		wg.Go(func() { w.Loop(ctx) })
	}
	rr := &reconsvc.Runner{Store: st, DataDir: dataDir, PublicURL: publicURL, Fetcher: &reconsvc.Fetcher{AllowPrivate: reconPrivate}, Log: log}
	wg.Go(func() { rr.Loop(ctx) })
	secrets, err := vault.Open(dataDir, os.Getenv("TAGPROOF_SECRET_KEY"))
	if err != nil {
		return err
	}
	if err := st.RecoverLoads(ctx); err != nil {
		return err
	}
	dialer := pull.Dialer{Shopify: os.Getenv("TAGPROOF_TEST_SHOPIFY"), Google: os.Getenv("TAGPROOF_TEST_GOOGLE")}
	if dialer.Shopify != "" || dialer.Google != "" {
		log.Warn("this server talks to simulated shops and analytics accounts, not to Shopify and Google")
	}
	for range 3 { // one slow shop holds up nobody else's
		pr := &pull.Runner{Store: st, Vault: secrets, Dial: dialer.Dial, Log: log, Keep: time.Duration(keepDays) * 24 * time.Hour}
		wg.Go(func() { pr.Loop(ctx) })
	}
	for range max(1, ao.workers) {
		ar := &auditsvc.Runner{Store: st, Auditor: sc, DataDir: dataDir, AllowPrivate: ao.allowPrivate, Log: log}
		wg.Go(func() { ar.Loop(ctx) })
	}
	for range 4 { // one that hangs holds up only the messages to itself
		dr := &deliver.Runner{Store: st, Notifier: sender, PublicURL: publicURL, Log: log}
		wg.Go(func() { dr.Loop(ctx) })
	}
	limits := health.Limits{Workers: max(1, workers), AuditWorkers: max(1, ao.workers), Scan: timeout, Audit: sc.AuditTimeout}
	hk := &health.Keeper{Store: st, Limits: limits, Log: log}
	wg.Go(func() { hk.Loop(ctx) })
	keeper := &tidy.Keeper{Store: st, DataDir: dataDir, Keep: time.Duration(keepDays) * 24 * time.Hour, Log: log}
	wg.Go(func() { keeper.Loop(ctx) })
	sched := &schedule.Scheduler{Store: st, Log: log}
	wg.Go(func() { sched.Loop(ctx) })
	wa := &watch.Watcher{Store: st, Log: log, AllowPrivate: ao.allowPrivate}
	wg.Go(func() { wa.Loop(ctx) })

	srv := &http.Server{
		Addr: addr,
		Handler: (&api.Server{Store: st, Scanner: sc, Token: token, PublicURL: publicURL, Version: version, Log: log, Ingest: hub, DataDir: dataDir,
			PublicAudit: ao.public, AuditWorkers: ao.workers, AuditAllowPrivate: ao.allowPrivate, TrustProxy: ao.trustProxy,
			Vault: secrets, Dial: dialer.Dial, Limits: limits, Notifier: sender, MailReady: mailer != nil, NotifyTo: notifyTo}).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute, // order exports can be large
		IdleTimeout:       2 * time.Minute,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("tagproof-server listening", "addr", addr, "data", dataDir, "workers", workers, "auth", token != "", "email", mailer != nil)

	select {
	case err := <-errc:
		stop()
		wg.Wait()
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	wg.Wait()
	return nil
}
