package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"tagproof/server/internal/backup"
	"tagproof/server/internal/store"
)

// Commands about the data directory: tagproof-server backup, restore, check-backup and upgrade.

const dataUsage = `tagproof-server backup  [-data dir] [-with-key] file.tar.gz   copy everything into one file, also while the server runs
tagproof-server check-backup file.tar.gz                     say whether that file is complete
tagproof-server restore [-data dir] file.tar.gz              put it into a new, empty data directory
tagproof-server upgrade [-data dir] [-dry-run]               bring the database to this version; -dry-run only tries it on a copy
`

// dataCommand runs one of them. known is false for anything else: that starts the server.
func dataCommand(ctx context.Context, args []string, out io.Writer) (known bool, err error) {
	if len(args) == 0 {
		return false, nil
	}
	name := args[0]
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() { io.WriteString(out, dataUsage) }
	dataDir := fs.String("data", env("TAGPROOF_DATA", "tagproof-data"), "")
	withKey := fs.Bool("with-key", false, "")
	dry := fs.Bool("dry-run", false, "")
	switch name {
	case "backup", "check-backup", "restore", "upgrade":
	case "help":
		io.WriteString(out, dataUsage+"tagproof-server -h                                           how to start the server\n")
		return true, nil
	default:
		return false, nil
	}
	if err := fs.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		return true, nil
	} else if err != nil {
		return true, err
	}
	file := fs.Arg(0)
	if (name == "upgrade") != (file == "") || fs.NArg() > 1 {
		return true, errors.New("wrong arguments\n" + dataUsage)
	}
	start := time.Now()
	switch name {
	case "upgrade":
		return true, upgradeData(ctx, *dataDir, *dry, out)
	case "backup":
		m, err := backup.Make(ctx, *dataDir, file, version, *withKey)
		if err != nil {
			return true, err
		}
		describe(out, m)
		if m.Key {
			fmt.Fprintln(out, "It holds the key for the stored secrets too: whoever has the file can use them.")
		} else {
			fmt.Fprintln(out, "Without the key for stored secrets (secret.key or TAGPROOF_SECRET_KEY). Keep that somewhere else: without it, shops and accounts must be connected again.")
		}
	case "check-backup":
		m, err := backup.Check(ctx, file)
		if err != nil {
			return true, err
		}
		describe(out, m)
		fmt.Fprintln(out, "Complete: every file and every row on its list is there.")
	case "restore":
		m, err := backup.Restore(ctx, file, *dataDir)
		if err != nil {
			return true, err
		}
		describe(out, m)
		fmt.Fprintf(out, "Restored to %s, every file and row checked.\n", *dataDir)
		if !m.Key {
			fmt.Fprintln(out, "Put secret.key there (or set TAGPROOF_SECRET_KEY) before you start the server, or connect shops and accounts again.")
		}
	}
	fmt.Fprintf(out, "Took %s.\n", time.Since(start).Round(time.Millisecond))
	return true, nil
}

func describe(out io.Writer, m backup.Manifest) {
	fmt.Fprintf(out, "Backup of %s, made by TagProof %s: %d projects, %d scans, %d audits, %d comparisons; %d files, %.1f MB.\n",
		m.Made.Format("2006-01-02 15:04 MST"), m.TagProof, m.Database.Rows["projects"], m.Database.Rows["scans"], m.Database.Rows["audits"], m.Database.Rows["recon_runs"], len(m.Files), float64(m.Bytes)/1e6)
}

func upgradeData(ctx context.Context, dataDir string, dry bool, out io.Writer) error {
	path := filepath.Join(dataDir, "tagproof.db")
	if _, err := os.Stat(path); err != nil {
		return err
	}
	var u *store.Upgrade
	if dry {
		tried, err := store.TryUpgrade(ctx, path)
		if err != nil {
			return fmt.Errorf("the upgrade was tried on a copy and failed; the database is as it was: %w", err)
		}
		if tried.From < tried.To {
			u = &tried
		}
	} else {
		release, err := store.Lock(dataDir)
		if err != nil {
			return err
		}
		defer release()
		st, did, err := store.OpenUpgraded(path)
		if err != nil {
			return err
		}
		defer st.Close()
		u = did
	}
	if u == nil {
		fmt.Fprintf(out, "Nothing to do: the database has version %d already.\n", store.Version)
		return nil
	}
	fmt.Fprintf(out, "Database version %d to %d in %s\n\n%-20s %10s %10s\n", u.From, u.To, u.Took.Round(time.Millisecond), "table", "before", "after")
	for _, r := range u.Rows {
		fmt.Fprintf(out, "%-20s %10d %10d\n", r.Table, r.Before, r.After)
	}
	if dry {
		fmt.Fprintln(out, "\nTried on a copy. The database itself is as it was. The server upgrades it by itself when it starts.")
	} else {
		fmt.Fprintf(out, "\nDone. The database as it was: %s (deleted after 30 days)\n", u.Backup)
	}
	return nil
}
