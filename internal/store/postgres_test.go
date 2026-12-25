package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/events"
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

func TestPostgresStartsTogether(t *testing.T) {
	t.Parallel()
	address := pgAddress(t)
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
		check(t, s.CreateSession(ctx, NewSession{TokenHash: []byte(fmt.Sprint(pid)), UserID: u.ID, TTL: time.Hour}))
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

func TestLeadership(t *testing.T) {
	t.Parallel()
	address := pgAddress(t)
	log := slog.New(slog.DiscardHandler)
	var working, most atomic.Int32
	began := make(chan int, 10)
	type server struct {
		*Store
		stop func()
	}
	var servers []server
	for i := range 3 {
		s, err := OpenPostgres(ctx, address)
		check(t, err)
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.Lead(runCtx, log, func(ctx context.Context) {
				most.Store(max(most.Load(), working.Add(1)))
				began <- i
				<-ctx.Done()
				working.Add(-1)
			})
		}()
		stop := sync.OnceFunc(func() { cancel(); <-done; s.Close() })
		defer stop()
		servers = append(servers, server{s, stop})
	}
	next := func() int {
		t.Helper()
		select {
		case i := <-began:
			return i
		case <-time.After(3 * leaderCheck):
			t.Fatal("nobody took over")
			return 0
		}
	}
	first := next()
	servers[first].stop() // a normal stop
	second := next()
	if second == first {
		t.Fatal("a stopped server took over")
	}
	// The connection breaks: the leader must stop working, and someone must go on.
	_, err := servers[3-first-second].r.ExecContext(ctx, "SELECT pg_terminate_backend(pid) FROM pg_locks WHERE locktype = 'advisory' AND granted AND database = (SELECT oid FROM pg_database WHERE datname = current_database()) AND ((classid::bigint << 32) | objid::bigint) = "+pgServerLock)
	check(t, err)
	next()
	time.Sleep(leaderCheck + time.Second)
	if n := working.Load(); n != 1 {
		t.Errorf("%d servers at work", n)
	}
}

func TestMessagesReachEveryServer(t *testing.T) {
	t.Parallel()
	address := pgAddress(t)
	runCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	log := slog.New(slog.DiscardHandler)
	var stores []*Store
	var buses []*events.Bus
	var inboxes []<-chan events.Event
	receive := func(i int, want string) {
		t.Helper()
		for {
			select {
			case e := <-inboxes[i]:
				if data, _ := json.Marshal(e.Data); e.Name == events.FeedUpdated && string(data) == want {
					return
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("server %d did not hear %s", i, want)
			}
		}
	}
	for i := range 2 {
		s, err := OpenPostgres(ctx, address)
		check(t, err)
		defer s.Close()
		b := events.NewBus()
		inbox, _ := b.Subscribe(5)
		stores, buses, inboxes = append(stores, s), append(buses, b), append(inboxes, inbox)
		wg.Go(func() { b.Connect(runCtx, s, log) })
		receive(i, "{}") // connected
	}
	buses[0].Publish(events.Event{Name: events.FeedUpdated, UserID: 6, Data: events.FeedUpdate{FeedID: 1}}) // not for us
	buses[0].Publish(events.Event{Name: events.FeedUpdated, UserID: 5, Data: events.FeedUpdate{FeedID: 2, NewArticles: 3}})
	for i := range inboxes {
		if e := <-inboxes[i]; e.UserID != 5 {
			t.Errorf("server %d got someone else's event", i)
		} else if data, _ := json.Marshal(e.Data); string(data) != `{"feed_id":2,"new_articles":3}` {
			t.Errorf("server %d got %s", i, data)
		}
	}
	// After a lost connection everyone is told to look again.
	_, err := stores[0].r.ExecContext(ctx, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE query LIKE 'LISTEN %' || md5(current_schema()) || '%'")
	check(t, err)
	receive(0, "{}")
	receive(1, "{}")
	buses[1].Publish(events.Event{Name: events.FeedUpdated, UserID: 5, Data: events.FeedUpdate{FeedID: 9}})
	receive(0, `{"feed_id":9,"new_articles":0}`)
}

// A machine that disappears must not keep the lock that all writes wait for.
func TestPostgresGivesUpOnLostWriters(t *testing.T) {
	t.Parallel()
	s, err := OpenPostgres(ctx, pgAddress(t))
	check(t, err)
	defer s.Close()
	var limit string
	check(t, s.w.QueryRowContext(ctx, "SHOW idle_in_transaction_session_timeout").Scan(&limit))
	if limit != "15s" {
		t.Errorf("limit %q", limit)
	}
}

func TestListenNoticesSilence(t *testing.T) {
	t.Parallel()
	address := pgAddress(t)
	s, err := OpenPostgres(ctx, address)
	check(t, err)
	defer s.Close()
	// Something between us and Postgres that swallows everything once it is dead.
	u, err := url.Parse(address)
	check(t, err)
	postgres := u.Host
	l, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	defer l.Close()
	var dead atomic.Bool
	pass := func(to, from net.Conn) {
		defer to.Close()
		buf := make([]byte, 4096)
		for {
			n, err := from.Read(buf)
			if err != nil {
				return
			}
			if !dead.Load() {
				to.Write(buf[:n])
			}
		}
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			pg, err := net.Dial("tcp", postgres)
			if err != nil {
				c.Close()
				return
			}
			go pass(pg, c)
			go pass(c, pg)
		}
	}()
	u.Host = l.Addr().String()
	s.address = u.String()
	runCtx, cancel := context.WithTimeout(ctx, 4*leaderCheck)
	defer cancel()
	var died time.Time
	err = s.listen(runCtx, 100*time.Millisecond, func() {
		time.AfterFunc(time.Second, func() { dead.Store(true) })
		died = time.Now().Add(time.Second)
	}, func(string) {})
	if died.IsZero() {
		t.Fatal("never connected:", err)
	}
	if took := time.Since(died); err == nil || runCtx.Err() != nil || took < 0 {
		t.Errorf("ended %v after the connection died: %v", took, err)
	}
}
