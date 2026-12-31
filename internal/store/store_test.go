package store

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
	"github.com/Kavinraja-G/DailyRill/internal/opml"
)

func TestOpenReopenAndPragmas(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := openDir(t, dir)
	newUser(t, s, "ann", true)
	for name, pool := range map[string]func(string, any){
		"writer": func(q string, v any) { check(t, s.w.QueryRowContext(ctx, q).Scan(v)) },
		"reader": func(q string, v any) { check(t, s.r.QueryRowContext(ctx, q).Scan(v)) },
	} {
		var mode string
		var sync, fk, full int
		pool("PRAGMA journal_mode", &mode)
		pool("PRAGMA synchronous", &sync)
		pool("PRAGMA foreign_keys", &fk)
		pool("PRAGMA fullfsync", &full)
		if mode != "wal" || sync != 2 || fk != 1 || full != 1 {
			t.Errorf("%s: journal_mode=%s synchronous=%d foreign_keys=%d fullfsync=%d", name, mode, sync, fk, full)
		}
	}
	if _, err := s.r.ExecContext(ctx, "DELETE FROM users"); err == nil {
		t.Error("the read pool can write")
	}
	check(t, s.Close())

	s = openDir(t, dir)
	check(t, s.Ping(ctx))
	if _, err := s.UserByName(ctx, "ANN"); err != nil {
		t.Fatal("user lost on reopen:", err)
	}
	_, err := s.w.ExecContext(ctx, "PRAGMA user_version = 99")
	check(t, err)
	check(t, s.Close())
	if _, err := Open(ctx, dir); err == nil || !strings.Contains(err.Error(), "newer DailyRill") {
		t.Fatalf("newer schema: %v", err)
	}
}

func TestSaveFetch(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	f := newFeed(t, s, u.ID, "https://a.example/feed", nil)
	seq := func() int { return count(t, s, "SELECT value FROM meta WHERE key = 'change_seq'") }
	past := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

	one := item("1", "original", past)
	if n := save(t, s, f.ID, one, item("2", "two", time.Time{}), item("3", "three", time.Now().Add(48*time.Hour)),
		item("4", "four", time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC))); n != 4 {
		t.Fatalf("added %d", n)
	}
	for _, a := range allArticles(t, s, u.ID) {
		if a.URL == one.URL {
			if !a.PublishedAt.Equal(past) {
				t.Errorf("date changed: %v", a.PublishedAt)
			}
		} else if d := time.Since(a.PublishedAt); d < 0 || d > time.Minute {
			t.Errorf("%s: zero, future or prehistoric date should become now, got %v", a.Title, a.PublishedAt)
		}
	}

	before := seq()
	if n := save(t, s, f.ID, one); n != 0 || seq() != before {
		t.Fatalf("unchanged item: added %d, change_seq %d -> %d", n, before, seq())
	}

	id := int64(count(t, s, "SELECT id FROM articles WHERE guid = '1'"))
	yes := true
	check(t, s.UpdateArticle(ctx, u.ID, id, &yes, &yes))
	before = seq()
	edited := item("1", "rewritten", time.Now())
	if n := save(t, s, f.ID, edited); n != 0 || seq() != before+1 {
		t.Fatalf("edit: added %d, change_seq %d -> %d", n, before, seq())
	}
	a, err := s.Article(ctx, u.ID, id)
	check(t, err)
	if !a.Read || !a.Starred || a.Title != "rewritten" || a.Content != "<p>rewritten</p>" || !a.PublishedAt.Equal(past) {
		t.Fatalf("edited article %+v", a)
	}
	for q, want := range map[string]int{"original": 0, "rewritten": 1} {
		list, _, err := s.Articles(ctx, u.ID, ArticleQuery{Search: q, Limit: 10})
		check(t, err)
		if len(list) != want {
			t.Errorf("search %q after edit: %d results", q, len(list))
		}
	}

	// Errors count up and a success resets them.
	for range 3 {
		_, err := s.SaveFetch(ctx, FetchOutcome{FeedID: f.ID, NextFetchAt: time.Now(), Error: "boom"})
		check(t, err)
	}
	if got := must(s.Feed(ctx, u.ID, f.ID)); got.ErrorCount != 3 || got.LastError != "boom" {
		t.Fatalf("after errors: %+v", got)
	}
	save(t, s, f.ID)
	if got := must(s.Feed(ctx, u.ID, f.ID)); got.ErrorCount != 0 || got.LastError != "" {
		t.Fatalf("after success: %+v", got)
	}

	// A permanent move is followed unless the user already has that address.
	other := newFeed(t, s, u.ID, "https://b.example/feed", nil)
	for _, c := range []struct{ moved, want string }{
		{other.URL, f.URL}, {"https://c.example/feed", "https://c.example/feed"},
	} {
		_, err := s.SaveFetch(ctx, FetchOutcome{FeedID: f.ID, NextFetchAt: time.Now(), Result: &feed.Result{NotModified: true, MovedTo: c.moved}})
		check(t, err)
		if got := must(s.Feed(ctx, u.ID, f.ID)).URL; got != c.want {
			t.Errorf("moved to %s: url is %s", c.moved, got)
		}
	}

	check(t, s.DeleteFeed(ctx, u.ID, f.ID))
	for _, o := range []FetchOutcome{fetched(f.ID, item("9", "late", past)), {FeedID: f.ID, Error: "boom"}} {
		if _, err := s.SaveFetch(ctx, o); !errors.Is(err, ErrNotFound) {
			t.Errorf("fetch of a deleted feed: %v", err)
		}
	}
	if n := count(t, s, "SELECT count(*) FROM articles"); n != 0 {
		t.Errorf("%d articles left", n)
	}
	// The search index is emptied with the feed.
	for _, word := range []string{"rewritten", "two", "three"} {
		if n := indexed(t, s, word); n != 0 {
			t.Errorf("%q still indexed", word)
		}
	}
}

func TestFolders(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	a := newFolder(t, s, u.ID, "a", nil)
	b := newFolder(t, s, u.ID, "b", &a.ID)
	c := newFolder(t, s, u.ID, "c", &b.ID)
	for name, move := range map[string][2]int64{"self": {a.ID, a.ID}, "child": {a.ID, b.ID}, "grandchild": {a.ID, c.ID}} {
		if _, err := s.UpdateFolder(ctx, u.ID, move[0], nil, true, &move[1]); !errors.Is(err, ErrCycle) {
			t.Errorf("%s: %v", name, err)
		}
	}
	f := newFeed(t, s, u.ID, "https://a.example/feed", &b.ID)
	check(t, s.DeleteFolder(ctx, u.ID, b.ID))
	folders := must(s.Folders(ctx, u.ID))
	if len(folders) != 2 || folders[1].ID != c.ID || *folders[1].ParentID != a.ID {
		t.Fatalf("folders %+v", folders)
	}
	if got := must(s.Feed(ctx, u.ID, f.ID)); got.FolderID == nil || *got.FolderID != a.ID {
		t.Fatalf("feed folder %v", got.FolderID)
	}
	check(t, s.DeleteFolder(ctx, u.ID, a.ID))
	if got := must(s.Feed(ctx, u.ID, f.ID)); got.FolderID != nil {
		t.Fatalf("feed should be at the top, got %v", *got.FolderID)
	}
}

func TestUsers(t *testing.T) {
	t.Parallel()
	s := open(t)
	admin := newUser(t, s, "root", true)
	yes, no := true, false
	lastAdmin := map[string]func() error{
		"demote":  func() error { _, err := s.UpdateUser(ctx, admin.ID, UserUpdate{IsAdmin: &no}); return err },
		"disable": func() error { _, err := s.UpdateUser(ctx, admin.ID, UserUpdate{Disabled: &yes}); return err },
		"delete":  func() error { return s.DeleteUser(ctx, admin.ID) },
	}
	bob := newUser(t, s, "bob", false)
	for name, fn := range lastAdmin {
		if err := fn(); !errors.Is(err, ErrLastAdmin) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A disabled second admin does not count.
	other := newUser(t, s, "other", true)
	_, err := s.UpdateUser(ctx, other.ID, UserUpdate{Disabled: &yes})
	check(t, err)
	if err := s.DeleteUser(ctx, admin.ID); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("delete with only a disabled spare: %v", err)
	}
	if u := must(s.UserByName(ctx, admin.Username)); !u.IsAdmin || u.Disabled {
		t.Fatalf("admin changed: %+v", u)
	}

	// Deleting a user removes everything, including nested folders.
	a := newFolder(t, s, bob.ID, "a", nil)
	b := newFolder(t, s, bob.ID, "b", &a.ID)
	c := newFolder(t, s, bob.ID, "c", nil)
	_, err = s.UpdateFolder(ctx, bob.ID, a.ID, nil, true, &c.ID) // parent with a higher id than its child
	check(t, err)
	f := newFeed(t, s, bob.ID, "https://a.example/feed", &b.ID)
	save(t, s, f.ID, item("1", "secretword", time.Now()))
	gone := newFeed(t, s, bob.ID, "https://b.example/feed", nil)
	check(t, s.DeleteFeed(ctx, bob.ID, gone.ID))
	check(t, s.CreateSession(ctx, NewSession{TokenHash: []byte("bob"), UserID: bob.ID, TTL: time.Hour}))
	check(t, s.LinkIdentity(ctx, bob.ID, "iss", "sub"))
	check(t, s.DeleteUser(ctx, bob.ID))
	for _, table := range []string{"folders", "feeds", "articles", "article_contents", "sessions", "identities", "deleted_feeds"} {
		if n := count(t, s, "SELECT count(*) FROM "+table); n != 0 {
			t.Errorf("%d rows left in %s", n, table)
		}
	}
	if n := indexed(t, s, "secretword"); n != 0 {
		t.Error("search index not emptied")
	}
	if err := s.DeleteUser(ctx, bob.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}
}

func TestSessionsAndIdentities(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "alice", true)
	v := newUser(t, s, "vic", false)
	live := func(token string) bool {
		_, _, err := s.SessionUser(ctx, []byte(token))
		if err != nil && !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
		return err == nil
	}
	for token, ttl := range map[string]time.Duration{"one": time.Hour, "two": time.Hour, "old": -time.Second} {
		check(t, s.CreateSession(ctx, NewSession{TokenHash: []byte(token), UserID: u.ID, TTL: ttl}))
	}
	check(t, s.CreateSession(ctx, NewSession{TokenHash: []byte("vic"), UserID: v.ID, TTL: time.Hour}))
	if !live("one") || live("old") || live("nope") {
		t.Fatal("expiry")
	}
	hash := "new"
	_, err := s.UpdateUser(ctx, u.ID, UserUpdate{PasswordHash: &hash, KeepSession: []byte("two")})
	check(t, err)
	if live("one") || !live("two") || !live("vic") {
		t.Fatal("password change must keep only the current session")
	}
	yes, no := true, false
	_, err = s.UpdateUser(ctx, v.ID, UserUpdate{Disabled: &yes})
	check(t, err)
	_, err = s.UpdateUser(ctx, v.ID, UserUpdate{Disabled: &no})
	check(t, err)
	if live("vic") {
		t.Fatal("disabling must end sessions for good")
	}
	// A session of a disabled account does not work, however it came to exist.
	_, err = s.UpdateUser(ctx, v.ID, UserUpdate{Disabled: &yes})
	check(t, err)
	check(t, s.CreateSession(ctx, NewSession{TokenHash: []byte("vic2"), UserID: v.ID, TTL: time.Hour}))
	if live("vic2") {
		t.Fatal("disabled user has a session")
	}

	check(t, s.LinkIdentity(ctx, u.ID, "iss", "s1"))
	check(t, s.LinkIdentity(ctx, u.ID, "iss", "s1"))
	if err := s.LinkIdentity(ctx, v.ID, "iss", "s1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stolen identity: %v", err)
	}
	var names []string
	for _, sub := range []string{"s2", "s3"} {
		w, err := s.CreateUserWithIdentity(ctx, "ALICE", "iss", sub)
		check(t, err)
		if w.ID == u.ID || w.IsAdmin || w.HasPassword || !w.OIDCLinked {
			t.Fatalf("new identity user %+v", w)
		}
		names = append(names, w.Username)
	}
	if !slices.Equal(names, []string{"ALICE-2", "ALICE-3"}) {
		t.Errorf("names %v", names)
	}
	if got := must(s.UserByIdentity(ctx, "iss", "s1")); got.ID != u.ID {
		t.Errorf("identity s1 now belongs to %d", got.ID)
	}
	before := count(t, s, "SELECT count(*) FROM users")
	if _, err := s.CreateUserWithIdentity(ctx, "zed", "iss", "s1"); err == nil {
		t.Error("a second account took a linked identity")
	}
	if count(t, s, "SELECT count(*) FROM users") != before {
		t.Error("half an account was left behind")
	}
}

func TestUpgrade(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := openDir(t, dir)
	u := newUser(t, s, "ann", true)
	newFeed(t, s, u.ID, "https://a.example/", nil)
	check(t, s.Close())

	first, err := migrationFiles.ReadFile("migrations/sqlite/0001_init.sql")
	check(t, err)
	with := func(second string) fstest.MapFS {
		return fstest.MapFS{"migrations/sqlite/0001_init.sql": {Data: first}, "migrations/sqlite/0002_next.sql": {Data: []byte(second)}}
	}
	// A broken step must leave the database exactly as it was.
	if _, err := openWith(ctx, dir, with("ALTER TABLE feeds ADD COLUMN x TEXT; SELECT nonsense;")); err == nil {
		t.Fatal("a broken migration went through")
	}
	s, err = openWith(ctx, dir, with("ALTER TABLE feeds ADD COLUMN x TEXT NOT NULL DEFAULT 'new';"))
	check(t, err)
	defer s.Close()
	if n := count(t, s, "SELECT count(*) FROM feeds WHERE x = 'new'"); n != 1 {
		t.Errorf("%d upgraded feeds", n)
	}
	list, _, err := s.Backups()
	check(t, err)
	if len(list) != 2 || !strings.HasPrefix(list[0].Name, preUpgradePrefix+"1-") {
		t.Fatalf("backups: %v", list)
	}
	check(t, s.Close())
	if _, err := Open(ctx, dir); err == nil {
		t.Fatal("the older program opened the newer database")
	}
	// The way back that the documentation promises.
	_, err = Restore(ctx, dir, filepath.Join(dir, "backups", list[0].Name))
	check(t, err)
	if s := openDir(t, dir); len(must(s.Feeds(ctx, u.ID))) != 1 {
		t.Error("the feed did not survive the way back")
	}
}

func TestRefreshHasAPause(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	f := newFeed(t, s, u.ID, "https://a.example/", nil)
	due := func() int { t.Helper(); return len(must(s.DueFeeds(ctx, time.Now()))) }
	for _, id := range []int64{0, f.ID} {
		save(t, s, f.ID, item("1", "a", time.Now()))
		check(t, s.QueueFeeds(ctx, u.ID, id))
		if due() != 0 {
			t.Errorf("id %d: fetched again at once", id)
		}
		_, err := s.w.ExecContext(ctx, "UPDATE feeds SET last_fetch_at = last_fetch_at - 60")
		check(t, err)
		check(t, s.QueueFeeds(ctx, u.ID, id))
		if due() != 1 {
			t.Errorf("id %d: not due after a minute", id)
		}
	}
	if err := s.QueueFeeds(ctx, u.ID, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown feed: %v", err)
	}
}

func TestImportRepairsAndSkips(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	list := []opml.Outline{
		{Children: []opml.Outline{{Title: "inside", FeedURL: "a.example/feed", SiteURL: "javascript:alert(1)"}}},
		{FeedURL: "ftp://b.example/feed"}, {FeedURL: "javascript:alert(1)"}, {FeedURL: "https://a.example/feed"},
	}
	for i, want := range []int{1, 0} {
		added, skipped, err := s.ImportOutlines(ctx, u.ID, list)
		if err != nil || added != want || added+skipped != 4 {
			t.Errorf("run %d: %d added, %d skipped, %v", i, added, skipped, err)
		}
	}
	folders, feeds := must(s.Folders(ctx, u.ID)), must(s.Feeds(ctx, u.ID))
	if len(folders) != 1 || folders[0].Name != "Untitled" || len(feeds) != 1 || feeds[0].URL != "https://a.example/feed" || feeds[0].SiteURL != "" {
		t.Errorf("got %+v, %+v", folders, feeds)
	}
}
