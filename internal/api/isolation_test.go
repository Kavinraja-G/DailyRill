package api

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/auth"
	"github.com/Kavinraja-G/DailyRill/internal/events"
	"github.com/Kavinraja-G/DailyRill/internal/feed"
	"github.com/Kavinraja-G/DailyRill/internal/store"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestIsolation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	site := feedSite(t)
	a, alice := e.user("alice", true)
	b, bob := e.user("bob", false)

	folder := func(token, body string) int64 {
		t.Helper()
		return decode[struct{ ID int64 }](t, e.call(token, "POST", "/folders", body, 201)).ID
	}
	aFolder := folder(alice, `{"name":"SECRET folder"}`)
	aSub := folder(alice, fmt.Sprintf(`{"name":"SECRET sub","parent_id":%d}`, aFolder))
	bFolder := folder(bob, `{"name":"bobs"}`)
	newFeed := func(uid int64, url string, folderID int64) int64 {
		t.Helper()
		f, err := e.d.Store.CreateFeed(ctx, uid, url, "", &folderID)
		e.check(err)
		return f.ID
	}
	aFeed := newFeed(a.ID, "https://SECRET.example/feed", aSub)
	aSpare := newFeed(a.ID, "https://SECRET2.example/feed", aFolder)
	bFeed := newFeed(b.ID, "https://bob.example/feed", bFolder)
	e.save(aFeed, item("SECRET-one", time.Now()), item("SECRET-two", time.Now()))
	e.save(bFeed, item("bob-one", time.Now()))
	aArticle := e.articles(alice, "").Articles[0].ID
	e.call(alice, "PATCH", fmt.Sprintf("/articles/%d", aArticle), `{"starred":true}`, 204)
	e.check(e.d.Store.SaveIcon(ctx, aFeed, &feed.Icon{ContentType: "image/png", Data: []byte("SECRET")}, time.Now()))
	aHash := auth.HashToken(alice)
	_, err := e.d.Store.AddPasskey(ctx, a.ID, store.Passkey{Name: "SECRET phone", CredentialID: []byte("id"), Credential: "{}"}, nil, aHash)
	e.check(err)
	aPasskey := must(e.d.Store.SecondFactor(ctx, a.ID)).Passkeys[0].ID
	aSession := must(e.d.Store.Sessions(ctx, a.ID))[0].ID
	bCursor := decode[struct{ Cursor string }](t, e.call(bob, "GET", "/changes", "", 200)).Cursor

	snapshot := func() (out string) {
		t.Helper()
		for _, path := range []string{"/folders", "/feeds", "/articles", "/articles?starred=true", "/changes", "/opml", "/me/security", fmt.Sprintf("/articles/%d", aArticle)} {
			body := e.call(alice, "GET", path, "", 200)
			// max_id and the changes cursor count writes by everyone.
			if path == "/changes" {
				body = regexp.MustCompile(`"cursor":"[^"]*"`).ReplaceAllString(body, "")
			}
			body = regexp.MustCompile(`"max_id":\d+`).ReplaceAllString(body, "")
			out += body
		}
		return out
	}
	before := snapshot()

	attacks := []struct{ route, path, body string }{
		{"PATCH /folders/{id}", "/folders/%A", `{"name":"mine"}`},
		{"PATCH /folders/{id}", "/folders/%A", `{"parent_id":null}`},
		{"PATCH /folders/{id}", "/folders/%S", fmt.Sprintf(`{"parent_id":%d}`, bFolder)},
		{"PATCH /folders/{id}", fmt.Sprintf("/folders/%d", bFolder), `{"parent_id":%A}`},
		{"DELETE /folders/{id}", "/folders/%A", ""},
		{"POST /folders", "/folders", `{"name":"x","parent_id":%A}`},
		{"PATCH /feeds/{id}", "/feeds/%F", `{"title":"mine"}`},
		{"PATCH /feeds/{id}", "/feeds/%F", `{"folder_id":null}`},
		{"PATCH /feeds/{id}", fmt.Sprintf("/feeds/%d", bFeed), `{"folder_id":%A}`},
		{"POST /feeds", "/feeds", `{"url":"` + site + `/feed","folder_id":%A}`},
		{"DELETE /feeds/{id}", "/feeds/%F", ""},
		{"POST /feeds/{id}/refresh", "/feeds/%F/refresh", ""},
		{"GET /feeds/{id}/icon", "/feeds/%F/icon", ""},
		{"GET /articles", "/articles?feed_id=%F", ""},
		{"GET /articles", "/articles?folder_id=%A", ""},
		{"GET /articles", "/articles?folder_id=%A&q=SECRET", ""},
		{"GET /articles", "/articles?feed_id=%F&q=%22", ""},
		{"DELETE /me/passkeys/{id}", fmt.Sprintf("/me/passkeys/%d", aPasskey), ""},
		{"DELETE /me/sessions/{id}", fmt.Sprintf("/me/sessions/%d", aSession), ""},
		{"GET /articles/{id}", "/articles/%X", ""},
		{"PATCH /articles/{id}", "/articles/%X", `{"read":true,"starred":false}`},
		{"POST /articles/mark-read", "/articles/mark-read", `{"max_id":1000000,"feed_id":%F}`},
		{"POST /articles/mark-read", "/articles/mark-read", `{"max_id":1000000,"folder_id":%A}`},
	}
	fill := strings.NewReplacer("%A", fmt.Sprint(aFolder), "%S", fmt.Sprint(aSub), "%F", fmt.Sprint(aFeed), "%X", fmt.Sprint(aArticle))
	for _, c := range attacks {
		method, _, _ := strings.Cut(c.route, " ")
		path := fill.Replace(c.path)
		w := e.serve(req{method: method, path: path, body: fill.Replace(c.body), token: bob})
		if w.Code != 404 {
			t.Errorf("%s %s %s: %d %s", method, path, fill.Replace(c.body), w.Code, w.Body)
		}
	}
	// A route with an id must not be left out of the list above. /users is for admins.
	for _, route := range e.srv.routes {
		if strings.Contains(route, "{id}") && !strings.Contains(route, "/users/") &&
			!slices.ContainsFunc(attacks, func(c struct{ route, path, body string }) bool { return c.route == route }) {
			t.Errorf("no isolation case for %s", route)
		}
	}

	// Actions without an id must stay within the caller's account.
	e.call(bob, "POST", "/articles/mark-read", `{"max_id":1000000}`, 200)
	e.call(bob, "POST", "/feeds/refresh", "", 202)
	e.call(bob, "DELETE", "/me/sessions", "", 204)
	if after := snapshot(); after != before {
		t.Errorf("alice's data changed:\n%s\n%s", before, after)
	}

	e.call(alice, "DELETE", fmt.Sprintf("/feeds/%d", aSpare), "", 204)
	for _, path := range []string{"/folders", "/feeds", "/articles", "/articles?q=SECRET", "/articles?starred=true",
		"/articles?unread=true", "/articles?order=oldest", "/changes", "/opml", "/me/security"} {
		if body := e.call(bob, "GET", path, "", 200); strings.Contains(body, "SECRET") {
			t.Errorf("bob sees alice's data at %s: %s", path, body)
		}
	}
	changes := decode[struct {
		Deleted []int64 `json:"deleted_feed_ids"`
	}](t, e.call(bob, "GET", "/changes?cursor="+bCursor, "", 200))
	if len(changes.Deleted) != 0 {
		t.Errorf("bob learns of alice's deleted feeds: %v", changes.Deleted)
	}

	// The same address is a separate feed for each user.
	e.call(bob, "POST", "/opml", `<opml version="2.0"><body><outline text="SECRET folder"><outline text="x" xmlUrl="https://SECRET.example/feed"/></outline></body></opml>`, 200)
	if after := e.call(alice, "GET", "/folders", "", 200) + e.call(alice, "GET", "/feeds", "", 200); strings.Contains(after, "bob") {
		t.Errorf("bob's import reached alice: %s", after)
	}
}

func TestEvents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a, _ := e.user("alice", true)
	b, bob := e.user("bob", false)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	r, err := http.NewRequest("GET", srv.URL+"/api/v1/events", nil)
	e.check(err)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: bob})
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(r)
	e.check(err)
	defer res.Body.Close()
	if res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal(res.Status, res.Header)
	}
	lines := bufio.NewScanner(res.Body)
	next := func() string {
		for lines.Scan() {
			if s := lines.Text(); s != "" {
				return s
			}
		}
		t.Fatal("stream ended", lines.Err())
		return ""
	}
	if got := next(); got != ": connected" {
		t.Fatal(got)
	}
	e.d.Bus.Publish(events.Event{Name: events.FeedUpdated, UserID: a.ID, Data: events.FeedUpdate{FeedID: 111}})
	e.d.Bus.Publish(events.Event{Name: events.FeedUpdated, UserID: b.ID, Data: events.FeedUpdate{FeedID: 222, NewArticles: 3}})
	if got := next() + "\n" + next(); got != "event: feed.updated\ndata: {\"feed_id\":222,\"new_articles\":3}" {
		t.Errorf("stream: %q", got)
	}
}
