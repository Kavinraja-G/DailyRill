package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fields checks that an object has exactly these keys, no more and no fewer.
func fields(t *testing.T, what, body string, want string) map[string]json.RawMessage {
	t.Helper()
	m := decode[map[string]json.RawMessage](t, body)
	got := strings.Join(slices.Sorted(maps.Keys(m)), " ")
	if w := strings.Join(slices.Sorted(slices.Values(strings.Fields(want))), " "); got != w {
		t.Errorf("%s: fields %q, want %q", what, got, w)
	}
	return m
}

func first(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	list := decode[[]json.RawMessage](t, string(raw))
	if len(list) == 0 {
		t.Fatal("empty list")
	}
	return string(list[0])
}

// The field lists are those each schema in openapi.yaml requires.
func TestResponseShapes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	site := feedSite(t)
	const (
		user    = "id username is_admin disabled has_password oidc_linked two_factor created_at"
		folder  = "id parent_id name"
		feedF   = "id folder_id url site_url title custom_title unread last_fetch_at next_fetch_at last_error icon"
		article = "id feed_id url title author excerpt image_url published_at read starred"
		status  = "version setup_required password_login oidc passkeys"
	)
	m := fields(t, "status", e.call("", "GET", "/status", "", 200), status)
	if string(m["oidc"]) != "null" || string(m["setup_required"]) != "true" {
		t.Error("status", m)
	}
	_, token := e.user("root", true)
	me := user + " settings"
	const settings = "theme accent view unread_only typeface text_size text_width remove_after_months"
	fields(t, "settings", string(fields(t, "me", e.call(token, "GET", "/me", "", 200), me)["settings"]), settings)
	fields(t, "change settings", e.call(token, "PATCH", "/me/settings", `{"theme":"light"}`, 200), settings)
	created := e.call(token, "POST", "/users", `{"username":"new","password":"long enough password"}`, 201)
	fields(t, "create user", created, user)
	id := decode[struct{ ID int64 }](t, created).ID
	fields(t, "update user", e.call(token, "PATCH", fmt.Sprintf("/users/%d", id), `{"is_admin":true}`, 200), user)
	fields(t, "users", first(t, fields(t, "user list", e.call(token, "GET", "/users", "", 200), "users")["users"]), user)
	fields(t, "login", e.call("", "POST", "/session", `{"username":"new","password":"long enough password"}`, 200), me)
	e.call(token, "DELETE", fmt.Sprintf("/users/%d", id), "", 204)

	for _, path := range []string{"/folders", "/feeds", "/articles", "/changes"} {
		if body := e.call(token, "GET", path, "", 200); strings.Contains(body, ":null") && !strings.Contains(body, `"next_cursor":null`) {
			t.Errorf("empty %s: %s", path, body)
		}
	}
	f := e.call(token, "POST", "/folders", `{"name":" News "}`, 201)
	fields(t, "create folder", f, folder)
	folderID := decode[struct{ ID int64 }](t, f).ID
	fields(t, "update folder", e.call(token, "PATCH", fmt.Sprintf("/folders/%d", folderID), `{"name":"n"}`, 200), folder)
	fields(t, "folders", first(t, fields(t, "folder list", e.call(token, "GET", "/folders", "", 200), "folders")["folders"]), folder)

	created = e.call(token, "POST", "/feeds", fmt.Sprintf(`{"url":%q,"folder_id":%d}`, site+"/feed", folderID), 201)
	fields(t, "create feed", created, feedF)
	feedID := decode[struct{ ID int64 }](t, created).ID
	fields(t, "update feed", e.call(token, "PATCH", fmt.Sprintf("/feeds/%d", feedID), `{"title":"Mine"}`, 200), feedF)
	fields(t, "feeds", first(t, fields(t, "feed list", e.call(token, "GET", "/feeds", "", 200), "feeds")["feeds"]), feedF)

	page := fields(t, "articles", e.call(token, "GET", "/articles", "", 200), "articles next_cursor max_id")
	fields(t, "article", first(t, page["articles"]), article)
	articleID := e.articles(token, "").Articles[0].ID
	fields(t, "article detail", e.call(token, "GET", fmt.Sprintf("/articles/%d", articleID), "", 200), article+" content")
	fields(t, "mark read", e.call(token, "POST", "/articles/mark-read", `{"max_id":99}`, 200), "marked changes")
	changes := fields(t, "changes", e.call(token, "GET", "/changes", "", 200), "articles removed_article_ids deleted_feed_ids cursor has_more")
	fields(t, "changed article", first(t, changes["articles"]), article)

	found := fields(t, "discover", e.call(token, "POST", "/feeds/discover", `{"url":"`+site+`"}`, 200), "candidates")
	fields(t, "candidate", first(t, found["candidates"]), "url title")
	fields(t, "import", e.call(token, "POST", "/opml", `<opml><body><outline text="a" xmlUrl="https://a.example/"/></body></opml>`, 200), "added skipped")
	if body := e.call(token, "GET", "/opml", "", 200); !strings.Contains(body, `text="Mine"`) || !strings.Contains(body, "https://a.example/") {
		t.Error("export:", body)
	}
	backups := fields(t, "backups", e.call(token, "GET", "/admin/backups", "", 200), "backups last_error managed every_hours keep")
	if string(backups["managed"]) != fmt.Sprint(!e.d.Store.OnPostgres()) {
		t.Errorf("managed is %s", backups["managed"])
	}
	if e.d.Store.OnPostgres() {
		e.call(token, "POST", "/admin/backups", "", 409)
	} else {
		backups = fields(t, "create backup", e.call(token, "POST", "/admin/backups", "", 201), "backups last_error managed every_hours keep")
		fields(t, "backup", first(t, backups["backups"]), "name size created_at")
	}

	e.call(token, "POST", fmt.Sprintf("/feeds/%d/refresh", feedID), "", 202)
	e.call(token, "DELETE", fmt.Sprintf("/feeds/%d", feedID), "", 204)
	e.call(token, "DELETE", fmt.Sprintf("/folders/%d", folderID), "", 204)

	errorBody := fields(t, "error", e.call(token, "GET", "/nothing", "", 404), "error")
	fields(t, "error detail", string(errorBody["error"]), "code message")
}

func TestErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	site := feedSite(t)
	me, token := e.user("root", true)
	a := decode[struct{ ID int64 }](t, e.call(token, "POST", "/folders", `{"name":"a"}`, 201)).ID
	e.call(token, "POST", "/feeds", `{"url":"`+site+`/feed"}`, 201)
	for _, c := range []struct {
		method, path, body string
		status             int
		code               string
	}{
		{"POST", "/feeds", `{"url":"` + site + `/feed"}`, 409, "already_subscribed"},
		{"POST", "/feeds", `{"url":"` + site + `/gone"}`, 422, "feed_unavailable"},
		{"POST", "/feeds/discover", `{"url":"` + site + `/gone"}`, 422, "feed_unavailable"},
		{"PATCH", fmt.Sprintf("/folders/%d", a), fmt.Sprintf(`{"parent_id":%d}`, a), 409, "folder_cycle"},
		{"POST", "/folders", `{"name":"  "}`, 400, "bad_request"},
		{"POST", "/folders", `{"name":"x","extra":1}`, 400, "bad_request"},
		{"POST", "/folders", `not json`, 400, "bad_request"},
		{"PATCH", "/folders/abc", `{}`, 404, "not_found"},
		{"POST", "/feeds/0/refresh", ``, 404, "not_found"},
		{"GET", "/articles?limit=0", ``, 400, "bad_request"},
		{"GET", "/articles?feed_id=-1", ``, 400, "bad_request"},
		{"GET", "/articles?unread=maybe", ``, 400, "bad_request"},
		{"GET", "/articles?order=random", ``, 400, "bad_request"},
		{"GET", "/articles?cursor=zz", ``, 400, "bad_cursor"},
		{"GET", "/articles?q=" + strings.Repeat("a", 201), ``, 400, "bad_request"},
		{"GET", "/changes?limit=x", ``, 400, "bad_request"},
		{"POST", "/articles/mark-read", `{}`, 400, "bad_request"},
		{"POST", "/articles/mark-read/undo", `{"changes":[]}`, 400, "bad_request"},
		{"POST", "/users", `{"username":"ROOT","password":"long enough password"}`, 409, "already_exists"},
		{"POST", "/users", `{"username":"x","password":"short"}`, 400, "bad_request"},
		{"POST", "/users", `{"username":"somebody","password":"somebody-2026"}`, 400, "bad_request"},
		{"PATCH", "/users/999", `{"password":"long enough password"}`, 404, "not_found"},
		{"PATCH", fmt.Sprintf("/users/%d", me.ID), `{"disabled":true}`, 409, "last_admin"},
		{"DELETE", fmt.Sprintf("/users/%d", me.ID), ``, 409, "last_admin"},
		{"PATCH", fmt.Sprintf("/users/%d", me.ID), `{"password":"long enough password"}`, 400, "bad_request"},
		{"DELETE", "/users/999", ``, 404, "not_found"},
		{"PATCH", "/me/settings", `{"theme":"pink"}`, 400, "bad_settings"},
		{"PATCH", "/me/settings", `{`, 400, "bad_request"},
		{"POST", "/me/data", `hello`, 400, "bad_file"},
		{"GET", "/changes?cursor=0.0.1", "", 410, "cursor_expired"},
		{"POST", "/opml", `<html/>`, 400, "bad_request"},
		{"POST", "/opml", `<opml><body>` + strings.Repeat(" ", maxOPML) + `</body></opml>`, 413, "too_large"},
		{"POST", "/folders", `{"name":"` + strings.Repeat("a", 70<<10) + `"}`, 400, "bad_request"},
		{"GET", "/auth/oidc/start", ``, 404, "not_found"},
		{"GET", "/auth/oidc/callback", ``, 404, "not_found"},
	} {
		body := e.call(token, c.method, c.path, c.body, c.status)
		if !strings.Contains(body, `"code":"`+c.code+`"`) {
			t.Errorf("%s %s: %s", c.method, c.path, body)
		}
	}
	// The size limit, not the name limit, must be what stopped the large body.
	if body := e.call(token, "POST", "/folders", `{"name":"`+strings.Repeat("a", 70<<10)+`"}`, 400); !strings.Contains(body, "too large") {
		t.Error(body)
	}
}

// Marking up to max_id covers everything the list could have shown, including an
// old-dated article with a high id, but nothing that arrived afterwards.
func TestMarkReadUpToListMaxID(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	u, token := e.user("root", true)
	if got := e.articles(token, "").MaxID; got != 0 {
		t.Fatal("max_id of an empty server:", got)
	}
	f, err := e.d.Store.CreateFeed(ctx, u.ID, "https://a.example/", "", nil)
	e.check(err)
	e.save(f.ID, item("new", time.Now()))
	e.save(f.ID, item("old-dated", time.Now().AddDate(-5, 0, 0)))
	page := e.articles(token, "?limit=1")
	if len(page.Articles) != 1 || page.Articles[0].Title != "new" || page.MaxID <= page.Articles[0].ID {
		t.Fatalf("page %+v", page)
	}
	e.save(f.ID, item("later", time.Now().AddDate(-10, 0, 0)))
	body := e.call(token, "POST", "/articles/mark-read", fmt.Sprintf(`{"max_id":%d}`, page.MaxID), 200)
	unread := e.articles(token, "?unread=true").Articles
	if !strings.Contains(body, `"marked":2`) || len(unread) != 1 || unread[0].Title != "later" {
		t.Errorf("%s, unread %+v", body, unread)
	}
	e.call(token, "POST", "/articles/mark-read/undo", strings.Replace(body, `,"marked":2`, "", 1), 204)
	if n := len(e.articles(token, "?unread=true").Articles); n != 3 {
		t.Errorf("%d unread after undoing it", n)
	}
}

// Each of these may hold a large feed in memory.
func TestFollowingManyAtOnce(t *testing.T) {
	t.Parallel()
	var active, peak atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		time.Sleep(50 * time.Millisecond)
		fmt.Fprint(w, `<rss version="2.0"><channel><title>T</title></channel></rss>`)
	}))
	defer site.Close()
	e := newEnv(t)
	_, token := e.user("root", true)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			path, want := "/feeds", 201
			if i%2 == 0 {
				path, want = "/feeds/discover", 200
			}
			w := e.serve(req{method: "POST", path: path, body: fmt.Sprintf(`{"url":"%s/%d"}`, site.URL, i), token: token})
			if w.Code != want {
				t.Errorf("%s: %d %s", path, w.Code, w.Body)
			}
		})
	}
	wg.Wait()
	if n := peak.Load(); n > 4 || n < 2 {
		t.Errorf("%d at once", n)
	}
}
