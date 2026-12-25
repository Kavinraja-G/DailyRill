package store

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
	"github.com/Kavinraja-G/DailyRill/internal/pgtest"
)

func pgAddress(t testing.TB) string {
	t.Helper()
	address := pgtest.URL(t)
	if address == "" {
		t.Skip("needs Postgres; see `make test-postgres`")
	}
	return address
}

func TestPostgresUpgrade(t *testing.T) {
	t.Parallel()
	address := pgAddress(t)
	first, err := migrationFiles.ReadFile("migrations/postgres/0001_init.sql")
	check(t, err)
	with := func(second string) fstest.MapFS {
		return fstest.MapFS{"migrations/postgres/0001_init.sql": {Data: first}, "migrations/postgres/0002_next.sql": {Data: []byte(second)}}
	}
	s, err := OpenPostgres(ctx, address)
	check(t, err)
	newUser(t, s, "ann", true)
	check(t, s.Close())
	// A broken step must leave the database exactly as it was.
	if _, err := openPostgresWith(ctx, address, with("ALTER TABLE users ADD COLUMN x TEXT; SELECT nonsense;")); err == nil {
		t.Fatal("a broken migration went through")
	}
	s, err = OpenPostgres(ctx, address)
	check(t, err)
	check(t, s.Close())
	s, err = openPostgresWith(ctx, address, with("ALTER TABLE users ADD COLUMN x TEXT NOT NULL DEFAULT 'new';"))
	check(t, err)
	if n := count(t, s, "SELECT count(*) FROM users WHERE x = 'new'"); n != 1 {
		t.Errorf("%d upgraded users", n)
	}
	check(t, s.Close())
	if _, err := OpenPostgres(ctx, address); err == nil || !strings.Contains(err.Error(), "newer DailyRill") {
		t.Errorf("the older program opened the newer database: %v", err)
	}
}

func TestPostgresOpensOnceAtATime(t *testing.T) {
	t.Parallel()
	address := pgAddress(t)
	unlock, err := LockPostgres(ctx, address)
	check(t, err)
	if _, err := LockPostgres(ctx, address); err == nil {
		t.Fatal("two servers got the lock")
	}
	other, err := LockPostgres(ctx, pgtest.New(t, os.Getenv("DAILYRILL_TEST_POSTGRES")))
	check(t, err) // another installation in the same database
	other()
	unlock()
	unlock, err = LockPostgres(ctx, address)
	check(t, err)
	unlock()

	// Several processes may start on an empty database together.
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			s, err := OpenPostgres(ctx, address)
			if err != nil {
				t.Error(err)
				return
			}
			s.Close()
		})
	}
	wg.Wait()
}

func TestPostgresAddress(t *testing.T) {
	for _, address := range []string{"", "mysql://x/y", "host=localhost", "postgres://u:sec%ret@h/d", "postgres://u:secret@h:port/d"} {
		if _, err := OpenPostgres(ctx, address); err == nil || strings.Contains(err.Error(), "ret@") {
			t.Errorf("%q: %v", address, err)
		}
	}
}

// Two processes write at once: the server, and commands such as reset-password.
func TestPostgresWritersFromTwoProcesses(t *testing.T) {
	t.Parallel()
	address := pgAddress(t)
	a, err := OpenPostgres(ctx, address)
	check(t, err)
	defer a.Close()
	b, err := OpenPostgres(ctx, address)
	check(t, err)
	defer b.Close()

	// Only one of many first admins may win.
	var wg sync.WaitGroup
	won := make(chan User, 20)
	for i := range 20 {
		s := []*Store{a, b}[i%2]
		wg.Go(func() {
			if u, err := s.CreateFirstAdmin(ctx, fmt.Sprintf("admin%d", i), "h"); err == nil {
				won <- u
			} else if !errors.Is(err, ErrConflict) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(won) != 1 {
		t.Fatalf("%d first admins", len(won))
	}
	u := <-won

	// Two admins who demote each other must not both succeed.
	second := newUser(t, a, "second", true)
	off := false
	for range 10 {
		wg.Go(func() { a.UpdateUser(ctx, u.ID, UserUpdate{IsAdmin: &off}) })
		wg.Go(func() { b.UpdateUser(ctx, second.ID, UserUpdate{IsAdmin: &off}) })
	}
	wg.Wait()
	if n := count(t, a, "SELECT count(*) FROM users WHERE is_admin = 1"); n != 1 {
		t.Errorf("%d admins left", n)
	}

	// A client that follows /changes while both write must miss nothing.
	var feeds []Feed
	for i := range 4 {
		feeds = append(feeds, newFeed(t, a, u.ID, fmt.Sprintf("https://%d.example/", i), nil))
	}
	done := make(chan struct{})
	for i, f := range feeds {
		s := []*Store{a, b}[i%2]
		wg.Go(func() {
			for n := range 40 {
				if _, err := s.SaveFetch(ctx, fetched(f.ID, item(fmt.Sprint(n), "t", time.Now()), item(fmt.Sprint(n, "b"), "t", time.Now()))); err != nil {
					t.Error(err)
				}
			}
		})
	}
	go func() { wg.Wait(); close(done) }()
	seen, cursor, highest := map[int64]bool{}, "", int64(0)
	for finished := false; !finished; {
		select {
		case <-done:
			finished = true // and look once more
		default:
		}
		limit := must(a.MaxArticleID(ctx))
		c := must(a.Changes(ctx, u.ID, cursor, 1000))
		for _, x := range c.Articles {
			if x.ID <= highest {
				t.Fatalf("article %d became visible after %d", x.ID, highest)
			}
			seen[x.ID] = true
		}
		cursor, highest = c.Cursor, max(highest, limit)
	}
	if len(seen) != 4*40*2 {
		t.Errorf("the client saw %d of %d articles", len(seen), 4*40*2)
	}
}

func TestPostgresSurvivesLostConnections(t *testing.T) {
	t.Parallel()
	s := func() *Store {
		s, err := OpenPostgres(ctx, pgAddress(t))
		check(t, err)
		return s
	}()
	defer s.Close()
	newUser(t, s, "ann", true)
	for range 2 {
		// What a restart of Postgres does to every connection.
		var pid int
		check(t, s.w.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid))
		_, err := s.r.ExecContext(ctx, "SELECT pg_terminate_backend(?)", pid)
		check(t, err)
		time.Sleep(1100 * time.Millisecond) // shorter gaps are not checked
		u := must(s.UserByName(ctx, "ANN"))
		check(t, s.CreateSession(ctx, []byte(fmt.Sprint(pid)), u.ID, time.Hour))
	}
	if _, err := s.r.ExecContext(ctx, "DELETE FROM users"); err == nil {
		t.Error("the read pool can write")
	}
}

// Text that one of the databases would refuse must be stored the same way by both.
func TestDifficultText(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	folder := newFolder(t, s, u.ID, "a\x00b\xff", nil)
	if folder.Name != "ab\uFFFD" {
		t.Errorf("folder %q", folder.Name)
	}
	f := newFeed(t, s, u.ID, "https://a.example/", nil)
	long := strings.Repeat("x", 5000)
	var words strings.Builder
	for i := range 200_000 {
		fmt.Fprintf(&words, "w%d ", i)
	}
	items := []feed.Item{
		{GUID: "zero\x00\xff", Title: "z\x00ero", HTML: "\x00", Text: "\xff"},
		{GUID: long, Title: long, Text: long, URL: "https://a.example/" + long},
		{GUID: "many", Title: "many", Text: words.String()},
		{GUID: "same", Title: "same", Text: strings.Repeat("same ", 50_000)},
	}
	if n := save(t, s, f.ID, items...); n != 4 {
		t.Fatalf("%d articles", n)
	}
	if n := save(t, s, f.ID, items...); n != 0 {
		t.Errorf("%d articles were not recognised again", n)
	}
	for q, want := range map[string]int{"zero": 1, "w77": 1, "same same": 1, "xxx": 1} {
		if list, _, err := s.Articles(ctx, u.ID, ArticleQuery{Search: q, Limit: 10}); err != nil || len(list) != want {
			t.Errorf("%s: %d results, %v", q, len(list), err)
		}
	}
}

// Pages must join up where the search changes from recent articles to the word index.
func TestSearchPagesAcrossTheWindow(t *testing.T) {
	t.Parallel()
	s := open(t)
	u, other := newUser(t, s, "ann", true), newUser(t, s, "bob", false)
	mine, theirs := newFeed(t, s, u.ID, "https://a.example/", nil), newFeed(t, s, other.ID, "https://a.example/", nil)
	var a, b []feed.Item
	for i := range recentWindow + 1500 {
		title := "plain"
		if i%100 == 0 || i < 30 {
			title = "salt"
		}
		a = append(a, item(fmt.Sprint(i), title, time.Now()))
		if i%10 == 0 {
			b = append(b, item(fmt.Sprint(i), "salt", time.Now()))
		}
	}
	save(t, s, mine.ID, a...)
	save(t, s, theirs.ID, b...)
	want := count(t, s, "SELECT count(*) FROM articles WHERE title = 'salt' AND user_id = ?", u.ID)
	for _, q := range []ArticleQuery{{}, {Oldest: true}, {FeedID: mine.ID}, {Unread: true}} {
		q.Search, q.Limit = "salt", 7
		seen, last := map[int64]bool{}, int64(0)
		for {
			list, next, err := s.Articles(ctx, u.ID, q)
			check(t, err)
			for _, x := range list {
				if seen[x.ID] || x.FeedID != mine.ID || (last != 0 && (x.ID > last) != q.Oldest) {
					t.Fatalf("%+v: article %d after %d", q, x.ID, last)
				}
				seen[x.ID], last = true, x.ID
			}
			if q.Cursor = next; next == "" {
				break
			}
		}
		if len(seen) != want {
			t.Errorf("%+v: %d of %d articles", q, len(seen), want)
		}
	}
}
