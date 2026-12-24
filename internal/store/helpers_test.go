package store

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
)

var ctx = context.Background()

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func openDir(t testing.TB, dir string) *Store {
	t.Helper()
	s, err := Open(ctx, dir)
	check(t, err)
	t.Cleanup(func() { s.Close() })
	return s
}

func open(t testing.TB) *Store { return openDir(t, t.TempDir()) }

func newUser(t testing.TB, s *Store, name string, admin bool) User {
	t.Helper()
	u, err := s.CreateUser(ctx, name, "hash", admin)
	check(t, err)
	return u
}

func newFeed(t testing.TB, s *Store, uid int64, url string, folder *int64) Feed {
	t.Helper()
	f, err := s.CreateFeed(ctx, uid, url, "", folder)
	check(t, err)
	return f
}

func newFolder(t testing.TB, s *Store, uid int64, name string, parent *int64) Folder {
	t.Helper()
	f, err := s.CreateFolder(ctx, uid, name, parent)
	check(t, err)
	return f
}

func item(guid, title string, published time.Time) feed.Item {
	return feed.Item{GUID: guid, URL: "https://example.com/" + guid, Title: title, HTML: "<p>" + title + "</p>", Text: title, Published: published}
}

func fetched(feedID int64, items ...feed.Item) FetchOutcome {
	return FetchOutcome{FeedID: feedID, NextFetchAt: time.Now().Add(time.Hour), Result: &feed.Result{Feed: &feed.Parsed{Title: "Feed", Items: items}}}
}

func save(t testing.TB, s *Store, feedID int64, items ...feed.Item) int {
	t.Helper()
	n, err := s.SaveFetch(ctx, fetched(feedID, items...))
	check(t, err)
	return n
}

func allArticles(t testing.TB, s *Store, uid int64) []Article {
	t.Helper()
	list, next, err := s.Articles(ctx, uid, ArticleQuery{Limit: 100000})
	check(t, err)
	if next != "" {
		t.Fatal("unexpected next page")
	}
	return list
}

func count(t testing.TB, s *Store, query string, args ...any) (n int) {
	t.Helper()
	check(t, s.r.QueryRowContext(ctx, query, args...).Scan(&n))
	return n
}

func openRaw(t testing.TB, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dsn(path))
	check(t, err)
	return db
}
