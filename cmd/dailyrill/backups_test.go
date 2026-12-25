package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/store"
)

func TestScheduledBackups(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) { // weeks pass at once in here
		st, err := store.Open(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		st.KeepBackups = 3
		newest := func() (store.Backup, int) {
			t.Helper()
			list, _, err := st.Backups()
			if err != nil {
				t.Fatal(err)
			}
			if len(list) == 0 {
				return store.Backup{}, 0
			}
			return list[0], len(list)
		}
		runCtx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		const every = 48 * time.Hour
		go func() { defer close(done); scheduledBackups(runCtx, st, slog.New(slog.DiscardHandler), every) }()
		defer func() { stop(); <-done }()

		time.Sleep(5 * time.Hour)
		if _, n := newest(); n != 0 {
			t.Error("backed up an empty server")
		}
		if _, err := st.CreateUser(ctx, "ann", "hash", true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour + time.Second)
		last, n := newest()
		if n != 1 {
			t.Fatalf("%d backups an hour after the first account", n)
		}
		for i := range 10 {
			time.Sleep(every - time.Hour)
			if b, _ := newest(); b.Name != last.Name {
				t.Fatalf("round %d: too early", i)
			}
			time.Sleep(time.Hour + 2*time.Second)
			b, n := newest()
			if b.Name == last.Name || n != min(i+2, 3) {
				t.Fatalf("round %d: newest %s, %d kept", i, b.Name, n)
			}
			last = b
		}

		// One made by hand counts, so the next comes a full round later.
		time.Sleep(every / 2)
		if _, err := st.Backup(ctx); err != nil {
			t.Fatal(err)
		}
		last, _ = newest()
		time.Sleep(every - time.Hour)
		if b, _ := newest(); b.Name != last.Name {
			t.Error("did not count the one made by hand")
		}

		// The folder is missing for a while. It recovers within the hour.
		folder := filepath.Join(dir, "backups")
		if err := os.Rename(folder, folder+"-away"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(folder, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Hour)
		if err := os.Remove(folder); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(folder+"-away", folder); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour + time.Second)
		if b, _ := newest(); b.Name == last.Name {
			t.Error("did not try again")
		}
	})
}
