package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/auth"
	"github.com/Kavinraja-G/DailyRill/internal/config"
	"github.com/Kavinraja-G/DailyRill/internal/events"
	"github.com/Kavinraja-G/DailyRill/internal/feed"
	"github.com/Kavinraja-G/DailyRill/internal/pgtest"
	"github.com/Kavinraja-G/DailyRill/internal/scheduler"
	"github.com/Kavinraja-G/DailyRill/internal/store"
)

var ctx = context.Background()

const password = "long enough password"

var passwordHash = sync.OnceValue(func() string {
	h, err := auth.HashPassword(ctx, password)
	if err != nil {
		panic(err)
	}
	return h
})

type env struct {
	t   *testing.T
	h   http.Handler
	srv *server
	d   Deps
}

func newEnv(t *testing.T, configure ...func(*Deps)) *env {
	t.Helper()
	open := func() (*store.Store, error) { return store.Open(ctx, t.TempDir()) }
	if address := pgtest.URL(t); address != "" {
		open = func() (*store.Store, error) { return store.OpenPostgres(ctx, address) }
	}
	st, err := open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.DiscardHandler)
	fetcher := feed.New(feed.Options{AllowPrivate: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}})
	bus := events.NewBus()
	d := Deps{
		Config: &config.Config{PasswordLogin: true}, Store: st, Fetcher: fetcher, Bus: bus, Log: log, Version: "test",
		Scheduler: scheduler.New(st, fetcher, bus, log, 2), // not running
	}
	for _, c := range configure {
		c(&d)
	}
	h, s := build(d)
	return &env{t, h, s, d}
}

func (e *env) check(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

// user makes an account and a session for it, without the cost of logging in.
func (e *env) user(name string, admin bool) (store.User, string) {
	e.t.Helper()
	u, err := e.d.Store.CreateUser(ctx, name, passwordHash(), admin)
	e.check(err)
	token, hash, err := auth.NewToken()
	e.check(err)
	e.check(e.d.Store.CreateSession(ctx, store.NewSession{TokenHash: hash, UserID: u.ID, TTL: time.Hour}))
	return u, token
}

type req struct {
	method, path, body, token, remote string
	header                            map[string]string
	cookies                           []*http.Cookie
}

func (e *env) serve(q req) *httptest.ResponseRecorder {
	var body io.Reader
	if q.body != "" {
		body = strings.NewReader(q.body)
	}
	path := q.path
	if !strings.HasPrefix(path, "http") {
		path = "http://rss.test/api/v1" + path
	}
	r := httptest.NewRequest(q.method, path, body)
	if q.remote != "" {
		r.RemoteAddr = q.remote
	}
	for k, v := range q.header {
		r.Header.Set(k, v)
	}
	for _, c := range q.cookies {
		r.AddCookie(c)
	}
	if q.token != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: q.token})
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// call expects a status and returns the body.
func (e *env) call(token, method, path, body string, want int) string {
	e.t.Helper()
	w := e.serve(req{method: method, path: path, body: body, token: token})
	if w.Code != want {
		e.t.Fatalf("%s %s %s: status %d, want %d: %s", method, path, body, w.Code, want, w.Body)
	}
	return w.Body.String()
}

func decode[T any](t *testing.T, body string) (v T) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return v
}

type articlePage struct {
	Articles []store.Article `json:"articles"`
	Next     *string         `json:"next_cursor"`
	MaxID    int64           `json:"max_id"`
}

func (e *env) articles(token, query string) articlePage {
	e.t.Helper()
	return decode[articlePage](e.t, e.call(token, "GET", "/articles"+query, "", 200))
}

func (e *env) save(feedID int64, items ...feed.Item) {
	e.t.Helper()
	_, err := e.d.Store.SaveFetch(ctx, store.FetchOutcome{FeedID: feedID, NextFetchAt: time.Now().Add(time.Hour),
		Result: &feed.Result{Feed: &feed.Parsed{Title: "Feed", Items: items}}})
	e.check(err)
}

func item(guid string, published time.Time) feed.Item {
	return feed.Item{GUID: guid, URL: "https://example.com/" + guid, Title: guid, HTML: "<p>" + guid + "</p>", Text: guid, Published: published}
}

// feedSite serves a small RSS feed at any path, and a page that links to it at /.
func feedSite(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			io.WriteString(w, `<html><head><link rel="alternate" type="application/rss+xml" title="News" href="/feed"></head></html>`)
		case "/gone":
			http.NotFound(w, r)
		default:
			fmt.Fprintf(w, `<rss version="2.0"><channel><title>Site</title><item><guid>%s</guid><title>Hello</title></item></channel></rss>`, r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}
