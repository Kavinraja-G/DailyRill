package store

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

func TestBackupDuringWrites(t *testing.T) {
	t.Parallel()
	s := openDir(t, t.TempDir())
	u := newUser(t, s, "ann", true)
	f := newFeed(t, s, u.ID, "https://a.example/", nil)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var writes int
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			writes++
			if _, err := s.SaveFetch(ctx, fetched(f.ID, item(fmt.Sprint(writes), "x", time.Now()))); err != nil {
				t.Error(err)
				return
			}
		}
	})
	var paths []string
	for range 3 {
		time.Sleep(20 * time.Millisecond)
		path, err := s.Backup(ctx)
		check(t, err)
		paths = append(paths, path)
	}
	close(stop)
	wg.Wait()
	for _, p := range paths {
		check(t, Verify(ctx, p))
	}
	list, lastErr, err := s.Backups()
	check(t, err)
	if lastErr != nil || len(list) != 3 || list[0].Size == 0 {
		t.Fatalf("backups %+v, %v", list, lastErr)
	}
}

func TestBackupRetention(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := openDir(t, dir)
	newUser(t, s, "ann", true)
	check(t, os.MkdirAll(s.backupDir(), 0o700))
	for i := range 10 {
		for _, prefix := range []string{backupPrefix, fmt.Sprintf("%s%d-", preUpgradePrefix, i%3)} {
			name := prefix + time.Date(2020, 1, i+1, 0, 0, 0, 0, time.UTC).Format(stampLayout) + ".db"
			check(t, os.WriteFile(filepath.Join(s.backupDir(), name), nil, 0o600)) // all have today's file date
		}
	}
	kept := func(prefix string) (days []string) {
		t.Helper()
		for _, b := range must(first(s.Backups())) {
			if strings.HasPrefix(b.Name, prefix) {
				days = append(days, b.CreatedAt.Format("0102"))
			}
		}
		return days
	}
	today := time.Now().UTC().Format("0102")
	must(s.Backup(ctx))
	if got := kept(backupPrefix); !slices.Equal(got, []string{today, "0110", "0109", "0108", "0107", "0106", "0105"}) {
		t.Errorf("kept %v", got)
	}
	if got := kept(preUpgradePrefix); len(got) != 10 {
		t.Errorf("an ordinary backup removed some from before an upgrade: %v", got)
	}
	s.KeepBackups = 3
	must(s.Backup(ctx))
	if got := kept(backupPrefix); !slices.Equal(got, []string{today, today, "0110"}) {
		t.Errorf("after keeping fewer: %v", got)
	}

	// An upgrade makes a copy whatever the settings are, and leaves the others alone.
	for i := range 20 {
		name := backupPrefix + time.Date(2019, 1, i+1, 0, 0, 0, 0, time.UTC).Format(stampLayout) + ".db"
		check(t, os.WriteFile(filepath.Join(s.backupDir(), name), nil, 0o600))
	}
	check(t, s.Close())
	script, err := migrationFiles.ReadFile("migrations/sqlite/0001_init.sql")
	check(t, err)
	s, err = openWith(ctx, dir, fstest.MapFS{"migrations/sqlite/0001_init.sql": {Data: script}, "migrations/sqlite/0002_next.sql": {Data: []byte("SELECT 1;")}})
	check(t, err)
	defer s.Close()
	if got := kept(backupPrefix); len(got) != 23 {
		t.Errorf("an upgrade left %d ordinary backups", len(got))
	}
	if got := kept(preUpgradePrefix); !slices.Equal(got, []string{today, "0110", "0109"}) {
		t.Errorf("from before an upgrade: %v", got)
	}
}

func first(list []Backup, _, err error) ([]Backup, error) { return list, err }

func TestRestore(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := openDir(t, dir)
	newUser(t, s, "ann", true)
	backup, err := s.Backup(ctx)
	check(t, err)
	newUser(t, s, "later", false)
	check(t, s.Close())

	names := func(path string) []string {
		d := t.TempDir()
		data, err := os.ReadFile(path)
		check(t, err)
		check(t, os.WriteFile(filepath.Join(d, dbName), data, 0o600))
		s := openDir(t, d)
		defer s.Close()
		var out []string
		for _, u := range must(s.Users(ctx)) {
			out = append(out, u.Username)
		}
		return out
	}

	// Damaged and unrelated files are refused and nothing changes.
	good, err := os.ReadFile(backup)
	check(t, err)
	corrupt := slices.Clone(good)
	for i := 4096; i < len(corrupt); i++ {
		corrupt[i] = 0xAB
	}
	unrelated := filepath.Join(t.TempDir(), "other.db")
	other := must(Open(ctx, t.TempDir()))
	_, err = other.w.ExecContext(ctx, "VACUUM INTO ?", unrelated)
	check(t, err)
	check(t, other.Close())
	db := openRaw(t, unrelated)
	_, err = db.ExecContext(ctx, "DROP TABLE meta")
	check(t, err)
	check(t, db.Close())
	before, err := os.ReadFile(filepath.Join(dir, dbName))
	check(t, err)
	bad := map[string][]byte{"empty": {}, "text": []byte("hello, not a database"), "truncated": good[:len(good)/2], "corrupt": corrupt}
	paths := []string{unrelated, filepath.Join(dir, "missing.db")}
	for name, data := range bad {
		p := filepath.Join(t.TempDir(), name)
		check(t, os.WriteFile(p, data, 0o600))
		paths = append(paths, p)
	}
	for _, p := range paths {
		if _, err := Restore(ctx, dir, p); err == nil {
			t.Errorf("%s was accepted", filepath.Base(p))
		}
	}
	after, err := os.ReadFile(filepath.Join(dir, dbName))
	check(t, err)
	if !slices.Equal(before, after) {
		t.Fatal("a refused restore changed the database")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "before-restore-*")); len(left) != 0 {
		t.Fatal("a refused restore moved files:", left)
	}

	kept, err := Restore(ctx, dir, backup)
	check(t, err)
	if got := names(filepath.Join(dir, dbName)); !slices.Equal(got, []string{"ann"}) {
		t.Fatalf("restored %v", got)
	}
	if got := names(kept); !slices.Equal(got, []string{"ann", "later"}) {
		t.Fatalf("kept %v", got)
	}
	_, err = Restore(ctx, dir, kept)
	check(t, err)
	s = openDir(t, dir)
	if n := len(must(s.Users(ctx))); n != 2 {
		t.Fatalf("round trip: %d users", n)
	}
}

// After a crash the newest changes are only in the write-ahead log. Restoring a
// backup keeps that log, and restoring the kept copy must bring the changes back.
func TestRestoreUndoAfterCrash(t *testing.T) {
	t.Parallel()
	s := openDir(t, t.TempDir())
	newUser(t, s, "ann", true)
	backup, err := s.Backup(ctx)
	check(t, err)
	newUser(t, s, "only-in-the-log", false)
	crashed := t.TempDir()
	for _, suffix := range []string{"", "-wal"} { // as a killed server leaves them
		check(t, copyFile(filepath.Join(crashed, dbName+suffix), filepath.Join(s.dir, dbName+suffix)))
	}
	kept, err := Restore(ctx, crashed, backup)
	check(t, err)
	_, err = Restore(ctx, crashed, kept)
	check(t, err)
	r := openDir(t, crashed)
	if _, err := r.UserByName(ctx, "only-in-the-log"); err != nil {
		t.Fatal("changes lost by undoing a restore:", err)
	}
}

// Characters that mean something in a URI must not change which file is used.
func TestOddFolderNames(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"a b", "hash#1", "per%41cent", "question?mode=memory"} {
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" && strings.Contains(name, "?") {
				t.Skip("not a legal file name")
			}
			parent := t.TempDir()
			dir := filepath.Join(parent, name)
			unlock, err := Lock(dir)
			check(t, err)
			defer unlock()
			s := openDir(t, dir)
			newUser(t, s, "ann", true)
			path, err := s.Backup(ctx)
			check(t, err)
			check(t, Verify(ctx, path))
			if _, err := os.Stat(filepath.Join(dir, "server.lock")); err != nil {
				t.Error("lock file is elsewhere:", err)
			}
			if entries, _ := os.ReadDir(parent); len(entries) != 1 {
				t.Errorf("stray files next to the data folder: %v", entries)
			}
		})
	}
}

const childEnv = "DAILYRILL_TEST_CHILD"

func child(mode, dir string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
	cmd.Env = append(os.Environ(), childEnv+"="+mode, "DAILYRILL_TEST_DIR="+dir)
	return cmd
}

// TestHelperProcess is the other process of the lock and crash tests.
func TestHelperProcess(t *testing.T) {
	dir := os.Getenv("DAILYRILL_TEST_DIR")
	switch os.Getenv(childEnv) {
	case "lock":
		unlock, err := Lock(dir)
		if errors.Is(err, ErrInUse) {
			fmt.Println("in-use")
		} else if err == nil {
			fmt.Println("locked")
			io.Copy(io.Discard, os.Stdin) // hold it until the parent closes the pipe
			unlock()
		} else {
			fmt.Println(err)
		}
	case "crash":
		s := must(Open(ctx, dir))
		feedID := must(strconv.ParseInt(os.Getenv("DAILYRILL_TEST_FEED"), 10, 64))
		for i := 0; ; i++ {
			guid := fmt.Sprintf("%s-%d", os.Getenv("DAILYRILL_TEST_ROUND"), i)
			must(s.SaveFetch(ctx, fetched(feedID, item(guid, "title "+guid, time.Now()))))
			fmt.Println("ack", guid)
		}
	default:
		t.Skip("helper for other tests")
	}
}

func TestLock(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	unlock, err := Lock(dir)
	check(t, err)
	if _, err := Lock(dir); !errors.Is(err, ErrInUse) {
		t.Fatalf("second holder: %v", err)
	}
	if _, err := Restore(ctx, dir, "whatever"); !errors.Is(err, ErrInUse) {
		t.Fatalf("restore while locked: %v", err)
	}
	out, err := child("lock", dir).Output()
	check(t, err)
	if !strings.HasPrefix(string(out), "in-use") {
		t.Fatalf("other process: %s", out)
	}
	unlock()

	// And the other way round; a killed holder releases it.
	cmd := child("lock", dir)
	stdin, err := cmd.StdinPipe()
	check(t, err)
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	check(t, err)
	check(t, cmd.Start())
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	check(t, err)
	if line != "locked\n" {
		t.Fatalf("child: %s", line)
	}
	if _, err := Lock(dir); !errors.Is(err, ErrInUse) {
		t.Fatalf("held by child: %v", err)
	}
	check(t, cmd.Process.Kill())
	cmd.Wait()
	unlock, err = Lock(dir)
	check(t, err)
	unlock()
}

func TestCrashDurability(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("needs SIGKILL")
	}
	dir := t.TempDir()
	s := openDir(t, dir)
	u := newUser(t, s, "ann", true)
	f := newFeed(t, s, u.ID, "https://a.example/", nil)
	check(t, s.Close())

	acked := []string{}
	for round := range 15 {
		cmd := child("crash", dir)
		cmd.Env = append(cmd.Env, fmt.Sprintf("DAILYRILL_TEST_FEED=%d", f.ID), fmt.Sprintf("DAILYRILL_TEST_ROUND=%d", round))
		stdout, err := cmd.StdoutPipe()
		check(t, err)
		check(t, cmd.Start())
		lines := bufio.NewScanner(stdout)
		started := len(acked)
		read := func() {
			if guid, ok := strings.CutPrefix(lines.Text(), "ack "); ok {
				acked = append(acked, guid)
			}
		}
		if lines.Scan() { // the child is up; kill it some way into its writing
			read()
			timer := time.AfterFunc(time.Duration(rand.IntN(60))*time.Millisecond, func() { cmd.Process.Kill() })
			for lines.Scan() {
				read()
			}
			timer.Stop()
		}
		cmd.Process.Kill()
		cmd.Wait()
		if len(acked) == started {
			t.Fatalf("round %d: the child wrote nothing", round)
		}

		s := must(Open(ctx, dir))
		var result string
		check(t, s.w.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result))
		if result != "ok" {
			t.Fatalf("round %d: %s", round, result)
		}
		have := map[string]bool{}
		for _, a := range allArticles(t, s, u.ID) {
			have[strings.TrimPrefix(a.URL, "https://example.com/")] = true
		}
		for _, guid := range acked {
			if !have[guid] {
				t.Fatalf("round %d: acknowledged write %s is gone", round, guid)
			}
		}
		if n := count(t, s, "SELECT count(*) FROM article_contents"); n != len(have) {
			t.Fatalf("round %d: half a transaction: %d articles, %d contents", round, len(have), n)
		}
		check(t, s.Close())
	}
}

func TestOldBackupsGoWhateverTheFolderIsCalled(t *testing.T) {
	t.Parallel()
	s := openDir(t, filepath.Join(t.TempDir(), "we[ird *? name"))
	for range keepBackups + 2 {
		_, err := s.Backup(ctx)
		check(t, err)
	}
	if list, _, err := s.Backups(); err != nil || len(list) != keepBackups {
		t.Errorf("%d backups, %v", len(list), err)
	}
}
