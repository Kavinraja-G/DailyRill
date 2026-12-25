package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
	"github.com/Kavinraja-G/DailyRill/internal/userdata"
)

func download(t testing.TB, s *Store, uid int64) []byte {
	t.Helper()
	var b bytes.Buffer
	check(t, s.ExportUserData(ctx, uid, &b, "test"))
	return b.Bytes()
}

func openData(t testing.TB, data []byte) *userdata.File {
	t.Helper()
	f, err := userdata.Open(bytes.NewReader(data), int64(len(data)))
	check(t, err)
	return f
}

// counts are the numbers of an import.
type counts struct{ Feeds, Articles, Updated, Skipped int }

func load(t testing.TB, s *Store, uid int64, data []byte) counts {
	t.Helper()
	out, err := s.ImportUserData(ctx, uid, openData(t, data), func(int) {})
	check(t, err)
	if out.Notes == nil || len(out.Notes) != 0 {
		t.Errorf("notes %q", out.Notes)
	}
	return counts{out.Feeds, out.Articles, out.Updated, out.Skipped}
}

// content is a data file as text, without when it was made.
func content(t testing.TB, data []byte) string {
	t.Helper()
	f := openData(t, data)
	f.CreatedAt = time.Time{}
	var b strings.Builder
	line := func(v any) { b.WriteString(asJSON(v)) }
	line(f.Info)
	for v, err := range f.Feeds() {
		check(t, err)
		line(v)
	}
	for v, err := range f.Articles(func(int) {}) {
		check(t, err)
		line(v)
	}
	return b.String()
}

// packed makes a data file from its parts.
func packed(t testing.TB, info userdata.Info, feeds []userdata.Feed, articles ...userdata.Article) []byte {
	t.Helper()
	var b bytes.Buffer
	check(t, userdata.Write(&b, info, feeds, func(yield func(userdata.Article, error) bool) {
		for _, a := range articles {
			if !yield(a, nil) {
				return
			}
		}
	}))
	return b.Bytes()
}

func changeSeq(t testing.TB, s *Store) int {
	return count(t, s, "SELECT value FROM meta WHERE key = 'change_seq'")
}

// reader makes a user with a bit of everything.
func reader(t testing.TB, s *Store) (User, []feed.Item) {
	t.Helper()
	yes := true
	u := newUser(t, s, "ann", true)
	must(s.UpdateSettings(ctx, u.ID, []byte(`{"theme":"light","text_size":1.4,"remove_after_months":1}`)))
	news := newFolder(t, s, u.ID, "News", nil)
	tech := newFolder(t, s, u.ID, `Tech  "&" <b>`, &news.ID)
	newFolder(t, s, u.ID, "Empty", &tech.ID)
	a, b := newFeed(t, s, u.ID, "https://a.example/feed?x=1&y=2", &tech.ID), newFeed(t, s, u.ID, "https://b.example/", nil)
	title := "Mine <3"
	must(s.UpdateFeed(ctx, u.ID, b.ID, &title, false, nil))
	now := time.Now()
	var items []feed.Item
	for i := range 1300 { // more than two batches
		it := item(fmt.Sprintf("https://a.example/%d", i), fmt.Sprintf("Story %d Ünï & <b>", i), now.Add(-time.Duration(i%700)*time.Hour))
		it.HTML = fmt.Sprintf(`<p>Text <a href="https://a.example/%d?a=1&amp;b=2" rel="noopener noreferrer nofollow" target="_blank">%d</a> river "quoted" \ 日本</p>`, i, i)
		it.Text, it.Author, it.ImageURL = fmt.Sprintf(`Text %d river "quoted" \ 日本`, i), "Ann & Bob", "https://a.example/i.png?a=1&b=2"
		it.Clean() // as everything from a feed is
		items = append(items, it)
	}
	save(t, s, a.ID, items...)
	save(t, s, b.ID, item("same", "Old", now.Add(-time.Hour)), item("gone", "Gone", now.Add(-time.Hour)))
	list := allArticles(t, s, u.ID)
	for i, art := range list {
		switch {
		case art.Title == "Gone":
			check(t, s.UpdateArticle(ctx, u.ID, art.ID, &yes, nil))
			check(t, s.write(ctx, func(tx *txn) error {
				_, err := tx.ExecContext(ctx, "UPDATE articles SET read_at = 1 WHERE id = ?", art.ID)
				return err
			}))
		case i%100 == 0:
			check(t, s.UpdateArticle(ctx, u.ID, art.ID, nil, &yes))
		}
	}
	must(s.MarkRead(ctx, u.ID, a.ID, 0, list[600].ID))
	if n := must(s.RemoveOldArticles(ctx, now)); n != 1 {
		t.Fatalf("%d removed", n)
	}
	return u, items
}

// From SQLite to the database under test, which is how people move to Postgres.
func TestUserDataMoves(t *testing.T) {
	t.Parallel()
	from, to := openDir(t, t.TempDir()), open(t)
	ann, items := reader(t, from)
	other := newUser(t, to, "someone", true) // so that ids differ
	save(t, to, newFeed(t, to, other.ID, "https://a.example/feed?x=1&y=2", nil).ID, items[:5]...)
	new := newUser(t, to, "ann", false)

	file := download(t, from, ann.ID)
	if strings.Contains(content(t, file), "remove_after") {
		t.Error("the file would start to remove articles")
	}
	if got, want := load(t, to, new.ID, file), (counts{Feeds: 2, Articles: 1301}); got != want {
		t.Errorf("loaded %+v, want %+v", got, want)
	}
	if a, b := content(t, file), content(t, download(t, to, new.ID)); a != b {
		al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
		for i := range min(len(al), len(bl)) {
			if al[i] != bl[i] {
				t.Fatalf("line %d differs:\n%.600s\n%.600s", i, al[i], bl[i])
			}
		}
		t.Fatalf("%d lines became %d", len(al), len(bl))
	}

	if due := must(to.DueFeeds(ctx, time.Now())); len(due) != 2 {
		t.Errorf("%d feeds are fetched after loading", len(due))
	}

	// What people see is the same too.
	view := func(s *Store, uid int64, q ArticleQuery) (out []string) {
		t.Helper()
		list, _, err := s.Articles(ctx, uid, q)
		check(t, err)
		for _, a := range list {
			a.ID, a.FeedID = 0, 0
			out = append(out, asJSON(a))
		}
		return out
	}
	for _, q := range []ArticleQuery{{Limit: 2000}, {Limit: 2000, Unread: true}, {Limit: 2000, Starred: true}, {Limit: 2000, Search: "river 日本"}, {Limit: 10, Search: "Story 77"}} {
		a, b := view(from, ann.ID, q), view(to, new.ID, q)
		if q.Search != "" { // ordered by arrival, which may differ
			slices.Sort(a)
			slices.Sort(b)
		}
		if len(a) == 0 || !slices.Equal(a, b) {
			t.Errorf("%+v: %d articles there, %d here", q, len(a), len(b))
		}
	}
	if n := len(allArticles(t, to, other.ID)); n != 5 {
		t.Errorf("someone else has %d articles", n)
	}

	// Again: nothing changes, so other devices have nothing to sync.
	seq := changeSeq(t, to)
	if got := load(t, to, new.ID, file); got != (counts{}) || changeSeq(t, to) != seq {
		t.Errorf("loading twice: %+v", got)
	}

	// The next fetch recognises everything, and the removed one stays away.
	var feedID int64
	for _, f := range must(to.Feeds(ctx, new.ID)) {
		if f.CustomTitle == "Mine <3" {
			if n := save(t, to, f.ID, item("same", "Old", time.Now()), item("gone", "Gone", time.Now())); n != 0 {
				t.Errorf("%d articles came back", n)
			}
		} else {
			feedID = f.ID
		}
	}
	seq = changeSeq(t, to)
	if n := save(t, to, feedID, items...); n != 0 || changeSeq(t, to) != seq {
		t.Errorf("a fetch found %d new ones and changed something: %v", n, changeSeq(t, to) != seq)
	}
	if got := must(to.Settings(ctx, new.ID)); got.Theme != "light" || got.TextSize != 1.4 || got.RemoveAfterMonths != 0 {
		t.Errorf("settings %+v", got)
	}
}

// What is here and what is in the file are added up.
func TestUserDataMerges(t *testing.T) {
	t.Parallel()
	s := open(t)
	u, other := newUser(t, s, "ann", true), newUser(t, s, "bob", false)
	yes := true
	must(s.UpdateSettings(ctx, u.ID, []byte(`{"theme":"system"}`)))
	mine := newFolder(t, s, u.ID, "Mine", nil)
	f := newFeed(t, s, u.ID, "https://a.example/", &mine.ID)
	names := []string{"both", "read here", "starred here", "read there", "starred there"}
	var items []feed.Item
	for _, n := range names {
		items = append(items, item(n, "here", time.Now()))
	}
	save(t, s, f.ID, items...)
	ids := map[string]int64{}
	for _, a := range allArticles(t, s, u.ID) {
		ids[strings.TrimPrefix(a.URL, "https://example.com/")] = a.ID
	}
	check(t, s.UpdateArticle(ctx, u.ID, ids["read here"], &yes, nil))
	check(t, s.UpdateArticle(ctx, u.ID, ids["starred here"], nil, &yes))
	readAt := time.Now().Add(-90 * 24 * time.Hour).Truncate(time.Second)

	article := func(guid string, change func(*userdata.Article)) userdata.Article {
		a := userdata.Article{Feed: "HTTPS://a.example/#x", GUID: guid, Title: "there", HTML: "<p>there</p>", PublishedAt: readAt}
		change(&a)
		return a
	}
	none := func(*userdata.Article) {}
	file := packed(t, userdata.Info{Settings: map[string]json.RawMessage{
		"theme": []byte(`"light"`), "Theme": []byte(`"light"`), "view": []byte(`"grid"`), "accent": []byte(`"javascript"`), "future": []byte(`1`), "remove_after_months": []byte(`1`), "Remove_After_Months": []byte(`1`),
	}, Folders: [][]string{{"Theirs"}, {"Mine"}, {"Mine", "Deeper"}, {}, {" "}}},
		[]userdata.Feed{{URL: "HTTPS://a.example/#x", CustomTitle: "Theirs", Folder: []string{"Theirs"}}, {URL: "ftp://bad.example"}, {URL: "https://new.example/", Title: "New", SiteURL: "javascript:1", Folder: []string{"Mine", "Deeper"}}},
		article("both", none), article("read here", none), article("starred here", none),
		article("read there", func(a *userdata.Article) { a.Read, a.ReadAt = true, readAt }),
		article("starred there", func(a *userdata.Article) { a.Starred = true }),
		article("new", none), article("new", none), article("", none),
		article("unknown feed", func(a *userdata.Article) { a.Feed = "https://nowhere.example/" }),
		article("both", func(a *userdata.Article) { *a = userdata.Article{Feed: a.Feed, GUID: "read here", Removed: true} }),
	)
	want := counts{Feeds: 1, Articles: 2, Updated: 2, Skipped: 4}
	if got := load(t, s, u.ID, file); got != want {
		t.Errorf("loaded %+v, want %+v", got, want)
	}
	state := func() (out []string) {
		for _, a := range allArticles(t, s, u.ID) {
			out = append(out, fmt.Sprintf("%s read=%v starred=%v", a.Title, a.Read, a.Starred))
		}
		slices.Sort(out)
		return out
	}
	if got := state(); !slices.Equal(got, []string{"here read=false starred=false", "here read=false starred=true", "here read=false starred=true",
		"here read=true starred=false", "here read=true starred=false", "there read=false starred=false", "there read=false starred=false"}) {
		t.Errorf("articles: %q", got)
	}
	if n := count(t, s, "SELECT count(*) FROM articles WHERE read_at = ?", readAt.Unix()); n != 1 {
		t.Error("when it was read there got lost")
	}
	feeds := must(s.Feeds(ctx, u.ID))
	if len(feeds) != 2 || feeds[0].CustomTitle != "" || *feeds[0].FolderID != mine.ID || feeds[1].Title != "New" || feeds[1].SiteURL != "" {
		t.Errorf("feeds: %+v", feeds)
	}
	if n := len(must(s.Folders(ctx, u.ID))); n != 4 { // Mine, Theirs, Deeper, Untitled
		t.Errorf("%d folders", n)
	}
	if got := must(s.Settings(ctx, u.ID)); got.Theme != "system" || got.View != "grid" || got.Accent != defaultSettings.Accent || got.RemoveAfterMonths != 0 {
		t.Errorf("settings: %+v", got)
	}
	if len(allArticles(t, s, other.ID)) != 0 || len(must(s.Feeds(ctx, other.ID))) != 0 {
		t.Error("someone else got something")
	}
}

// People may want back what the cleanup removed.
func TestUserDataBringsBackRemoved(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	f := newFeed(t, s, u.ID, "https://a.example/", nil)
	save(t, s, f.ID, item("1", "one", time.Now()), item("2", "two", time.Now()))
	must(s.MarkRead(ctx, u.ID, 0, 0, 1<<40))
	file := download(t, s, u.ID)
	before := allArticles(t, s, u.ID)
	cursor := must(s.Changes(ctx, u.ID, "", 100)).Cursor
	must(s.UpdateSettings(ctx, u.ID, []byte(`{"remove_after_months":1}`)))
	if n := must(s.RemoveOldArticles(ctx, time.Now().AddDate(0, 2, 0))); n != 2 {
		t.Fatal(n)
	}
	if got := load(t, s, u.ID, file); got.Articles != 2 {
		t.Errorf("loaded %+v", got)
	}
	// With their old ids: a client that has not heard of the removal keeps them,
	// and one that has gets them again.
	if after := allArticles(t, s, u.ID); !slices.Equal(after, before) {
		t.Errorf("before %+v\nafter %+v", before, after)
	}
	if c := must(s.Changes(ctx, u.ID, cursor, 100)); len(c.Articles) != 2 || len(c.RemovedArticleIDs) != 0 {
		t.Errorf("clients hear %+v", c)
	}
	if n := indexed(t, s, "two"); n != 1 {
		t.Errorf("%d entries in the search index", n)
	}
	// They can be removed again, and new articles still get new ids.
	if n := must(s.RemoveOldArticles(ctx, time.Now().AddDate(0, 2, 0))); n != 2 {
		t.Errorf("%d removed the second time", n)
	}
	save(t, s, f.ID, item("3", "three", time.Now()))
	if a := allArticles(t, s, u.ID); len(a) != 1 || a[0].ID <= before[0].ID || a[0].ID <= before[1].ID {
		t.Errorf("new article %+v", a)
	}
}

func TestUserDataIsNotTrusted(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	const url = "https://a.example/"
	deep := make([]string, 100)
	for i := range deep {
		deep[i] = fmt.Sprint(i)
	}
	file := packed(t, userdata.Info{Folders: [][]string{deep}}, []userdata.Feed{{URL: url}},
		userdata.Article{Feed: url, GUID: "script", Title: "a\x00 <script>\n x", URL: "javascript:alert(1)", ImageURL: "data:image/svg+xml,x",
			HTML: `<p onclick="x()">Hi<script>alert(1)</script><a href="javascript:x">l</a><img src=x onerror=1><iframe src="https://x"></iframe></p>` + "\x00\xff"},
		userdata.Article{Feed: url, GUID: "future", PublishedAt: time.Now().AddDate(5, 0, 0), Read: true, ReadAt: time.Now().AddDate(5, 0, 0)},
		userdata.Article{Feed: url, GUID: "nested", HTML: strings.Repeat("<div>", 100_000)},
		userdata.Article{Feed: url, GUID: strings.Repeat("long", 5000), HTML: "x"},
		userdata.Article{Feed: url, GUID: "'; DROP TABLE articles; --", Title: `{"a":1}`, HTML: "<p>\\u0000 \\ ' \"</p>"},
	)
	if got := load(t, s, u.ID, file); got.Articles != 5 {
		t.Errorf("loaded %+v", got)
	}
	for _, a := range allArticles(t, s, u.ID) {
		d := must(s.Article(ctx, u.ID, a.ID))
		for _, bad := range []string{"script>", "onclick", "onerror", "javascript", "iframe", "\x00"} {
			if strings.Contains(d.Content+a.URL+a.ImageURL, bad) {
				t.Errorf("%q in %.200q", bad, d.Content+a.URL+a.ImageURL)
			}
		}
		if a.PublishedAt.After(time.Now().Add(time.Second)) {
			t.Error("from the future:", a.PublishedAt)
		}
	}
	if n := count(t, s, "SELECT count(*) FROM articles WHERE read_at > ?", time.Now().Unix()+1); n != 0 {
		t.Error("read in the future, so it would never be cleaned up")
	}
	if n := len(must(s.Folders(ctx, u.ID))); n != maxFolderDepth {
		t.Errorf("%d folders deep", n)
	}
	// Whatever got in also gets out and in again.
	if got := load(t, s, u.ID, download(t, s, u.ID)); got != (counts{}) {
		t.Errorf("own file: %+v", got)
	}

	// A file with damaged bits changes nothing at all.
	seq, file2 := changeSeq(t, s), packed(t, userdata.Info{Folders: [][]string{{"No"}}}, []userdata.Feed{{URL: "https://no.example/"}}, userdata.Article{Feed: url, GUID: "no", HTML: strings.Repeat("text ", 1000)})
	file2[bytes.Index(file2, []byte("articles.jsonl"))+30] ^= 1
	if _, err := s.ImportUserData(ctx, u.ID, openData(t, file2), func(int) {}); !errors.Is(err, userdata.ErrDamaged) {
		t.Error(err)
	}
	if changeSeq(t, s) != seq || len(must(s.Feeds(ctx, u.ID))) != 1 || len(must(s.Folders(ctx, u.ID))) != maxFolderDepth {
		t.Error("a damaged file changed something")
	}
}

// Two browsers load at once, the feed is fetched, and one load is interrupted.
func TestUserDataWhileOthersWrite(t *testing.T) {
	t.Parallel()
	from, s := openDir(t, t.TempDir()), open(t)
	ann, items := reader(t, from)
	file := download(t, from, ann.ID)
	u := newUser(t, s, "ann", true)
	f := newFeed(t, s, u.ID, "https://a.example/feed?x=1&y=2", nil)

	stopped, stop := context.WithCancel(ctx)
	if _, err := s.ImportUserData(stopped, u.ID, openData(t, file), func(p int) {
		if p > 60 {
			stop()
		}
	}); !errors.Is(err, context.Canceled) {
		t.Error("interrupted:", err)
	}
	if n := len(allArticles(t, s, u.ID)); n == 0 || n > 1000 {
		t.Errorf("%d articles after half of the file", n)
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if _, err := s.ImportUserData(ctx, u.ID, openData(t, file), func(int) {}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Go(func() {
		for range 10 {
			if _, err := s.SaveFetch(ctx, fetched(f.ID, items[:300]...)); err != nil && !errors.Is(err, ErrConflict) {
				t.Error(err)
			}
		}
	})
	wg.Wait()
	if n, m := len(allArticles(t, s, u.ID)), count(t, s, "SELECT count(*) FROM article_search"); n != 1301 || m != 1301 {
		t.Errorf("%d articles, %d in the index", n, m)
	}
	if got := load(t, s, u.ID, file); got != (counts{}) {
		t.Errorf("not finished: %+v", got)
	}
}

func TestExportUserDataStops(t *testing.T) {
	t.Parallel()
	s := open(t)
	u, _ := reader(t, s)
	r, w := io.Pipe()
	r.CloseWithError(io.ErrClosedPipe) // the browser went away
	if err := s.ExportUserData(ctx, u.ID, w, "test"); !errors.Is(err, io.ErrClosedPipe) {
		t.Error(err)
	}
	if err := s.ExportUserData(ctx, 999, io.Discard, "test"); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
}

// Batches keep memory small, whatever part of an entry is large.
func TestImportBatches(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("x", 1<<20)
	articles := []userdata.Article{{Feed: big}, {GUID: big}, {URL: big}, {Title: big}, {Author: big}, {ImageURL: big}, {HTML: big}, {Title: "small"}}
	var sizes []int
	for batch, err := range batches(func(yield func(userdata.Article, error) bool) {
		for _, a := range articles {
			if !yield(a, nil) {
				return
			}
		}
	}) {
		check(t, err)
		sizes = append(sizes, len(batch))
	}
	if !slices.Equal(sizes, []int{4, 4}) {
		t.Errorf("articles in batches of %v", sizes)
	}
	sizes = nil
	stop := errors.New("stop")
	for batch, err := range batches(func(yield func(userdata.Feed, error) bool) {
		for i := range 1201 {
			f := userdata.Feed{}
			if i < 8 {
				f = []userdata.Feed{{URL: big}, {SiteURL: big}, {Title: big}, {CustomTitle: big}, {Folder: []string{big, big}}, {Folder: []string{big, big}}, {}, {}}[i]
			}
			if !yield(f, nil) {
				return
			}
		}
		yield(userdata.Feed{}, stop)
	}) {
		if err != nil {
			if err != stop {
				t.Error(err)
			}
			break
		}
		sizes = append(sizes, len(batch))
	}
	if !slices.Equal(sizes, []int{4, 2, 500, 500, 195}) {
		t.Errorf("feeds in batches of %v", sizes)
	}
}

// Postgres cannot index long addresses, and one must not stop the whole import.
func TestImportLongAddress(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	address := func(n int) string { // not compressible, or Postgres would take more
		b := []byte("https://a.example/")
		for x := uint32(1); len(b) < n; x = x*1664525 + 1013904223 {
			b = append(b, "abcdefghijklmnopqrstuvwxyz234567"[x>>27])
		}
		return string(b)
	}
	got := load(t, s, u.ID, packed(t, userdata.Info{}, []userdata.Feed{{URL: address(2000)}, {URL: address(2001)}, {URL: address(5000)}, {URL: "https://b.example/"}}))
	if got != (counts{Feeds: 2, Skipped: 2}) {
		t.Errorf("%+v", got)
	}
}

// All of these are the same feed, but the articles may use any of the addresses.
func TestImportTooManyFeeds(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	var feeds []userdata.Feed
	for i := range 7 {
		feeds = append(feeds, userdata.Feed{URL: fmt.Sprintf("https://a.example/#%d%s", i, strings.Repeat("x", 3<<20))})
	}
	if got := load(t, s, u.ID, packed(t, userdata.Info{}, feeds[:6])); got != (counts{Feeds: 1}) {
		t.Errorf("%+v", got)
	}
	_, err := s.ImportUserData(ctx, u.ID, openData(t, packed(t, userdata.Info{}, feeds)), func(int) {})
	if err != userdata.ErrTooMany {
		t.Error(err)
	}
}
