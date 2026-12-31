package store

import (
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
	"github.com/Kavinraja-G/DailyRill/internal/userdata"
)

// makeDB writes an SQLite file.
func makeDB(t testing.TB, statements ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "export.sqlite")
	db, err := sql.Open("sqlite", fileURI(path, ""))
	check(t, err)
	for _, s := range statements {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%v: %.200s", err, s)
		}
	}
	check(t, db.Close())
	return path
}

// The columns that matter, as they are in real exports.
var freshTables = []string{
	`CREATE TABLE category (id INTEGER PRIMARY KEY, name TEXT, attributes TEXT)`,
	`CREATE TABLE feed (id INTEGER PRIMARY KEY, url TEXT, kind INT DEFAULT 0, category INT, name TEXT, website TEXT, httpAuth TEXT, ttl INT DEFAULT 0)`,
	`CREATE TABLE entry (id BIGINT PRIMARY KEY, guid TEXT, title TEXT, author TEXT, content TEXT, link TEXT, date INT, lastUserModified INT,
		hash BINARY(16) DEFAULT 'not a number', is_read INT DEFAULT 0, is_favorite INT DEFAULT 0, id_feed INT, attributes TEXT)`,
	`CREATE TABLE tag (id INTEGER PRIMARY KEY, name TEXT)`,
	`INSERT INTO category VALUES (1, 'Uncategorized', ''), (2, 'News &amp; &lt;b&gt;', ''), (3, 'Empty', '')`,
}

func importFile(t testing.TB, s *Store, uid int64, path string) (Imported, error) {
	t.Helper()
	f, err := os.Open(path)
	check(t, err)
	defer f.Close()
	src, err := OpenImport(f)
	if err != nil {
		return Imported{}, err
	}
	defer src.Close()
	return s.ImportUserData(ctx, uid, src, func(int) {})
}

func TestImportFreshRSS(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	long := "https://a.example/" + strings.Repeat("x", 800)
	path := makeDB(t, append(slices.Clone(freshTables),
		`INSERT INTO tag VALUES (1, 'Later')`,
		`INSERT INTO feed (id, url, category, name, website) VALUES (1, 'https://a.example/f?x=1&amp;y=2', 2, 'A &amp; &quot;b&quot;', 'https://a.example/?a&amp;b'), (2, 'https://b.example/', 1, 'B', '')`,
		`INSERT INTO feed (id, url, category, name, httpAuth) VALUES (3, 'https://c.example/feed', 99, 'Private', '`+base64.StdEncoding.EncodeToString([]byte("me:p:w@d"))+`')`,
		`INSERT INTO feed (id, url, category, name, kind, ttl) VALUES (4, 'https://d.example/', 2, 'Scraped', 10, 0), (5, 'https://e.example/', 2, 'Json', 25, 0), (6, 'https://f.example/', 2, 'Muted', 0, -3600)`,
		`INSERT INTO entry (id, id_feed, guid, title, author, content, link, date, is_read, is_favorite, lastUserModified, attributes) VALUES
			(10, 1, 'https://a.example/1?x=1&amp;y=2', 'AT&amp;amp;T &amp;#8217; Vec&lt;T&gt;', ';Ann &amp; Co; Bob', '<p>Hi <b>you</b><script>x</script></p>', 'https://a.example/1?x=1&amp;y=2', 1700000000, 1, 0, 1700001000, '{"thumbnail":{"url":"https://a.example/t.jpg"}}'),
			(11, 1, '7cb2a4393172e0df2b8d981b428562ab0279cf8f', 'No id', '', 'text', 'https://a.example/2?x=1&amp;y=2', 1700000001, 0, 1, NULL, '{"enclosures":[{"url":"https://a.example/p.mp3","type":"audio/mpeg"},{"url":"https://a.example/e.png","type":"image/png"}]}'),
			(12, 1, 'a411bd699b6de4a9a02e34f6a08335445273541e', 'No id, no link', '', 'only text', '', 1700000002, 0, 0, NULL, 'not json'),
			(13, 1, 'https://a.example/wiki/', 'Letters lost', '', 'x', 'https://a.example/wiki/日本', 1700000003, 1, 1, 0, NULL),
			(14, 1, '`+long[:767]+`', 'Cut off', '', 'x', '`+long+`', 1700000004, 0, 0, NULL, NULL),
			(15, 1, '0123456789abcdef0123456789abcdef01234567', 'A commit', '', 'x', 'https://a.example/?id=0123456789abcdef0123456789abcdef01234567', 1700000005, 0, 0, NULL, NULL),
			(16, 1, 'untitled', 'https://a.example/3', '', '<p>The text is all there is</p><img src="https://a.example/first.png">', 'https://a.example/3', 1700000006, 0, 0, NULL, NULL),
			(17, 2, 'https://b.example/%E6%97%A5', 'Escaped', '', 'x', 'https://b.example/%E6%97%A5', 0, 0, 0, NULL, NULL),
			(18, 77, 'lost', 'Without a feed', '', 'x', '', 1700000008, 0, 0, NULL, NULL)`)...)
	got, err := importFile(t, s, u.ID, path)
	check(t, err)
	if (counts{got.Feeds, got.Articles, got.Updated, got.Skipped}) != (counts{6, 8, 0, 1}) {
		t.Errorf("%+v", got)
	}
	if len(got.Notes) != 3 || !strings.HasSuffix(got.Notes[0], ": Scraped.") || !strings.HasSuffix(got.Notes[1], ": Muted.") || !strings.Contains(got.Notes[2], "Labels") {
		t.Errorf("notes %q", got.Notes)
	}
	folders := map[int64]string{}
	for _, f := range must(s.Folders(ctx, u.ID)) {
		folders[f.ID] = f.Name
	}
	var feeds []string
	var first Feed
	for _, f := range must(s.Feeds(ctx, u.ID)) {
		where := ""
		if f.FolderID != nil {
			where = folders[*f.FolderID]
		}
		feeds = append(feeds, strings.Join([]string{f.URL, f.Title, f.SiteURL, where}, "|"))
		if f.URL == "https://a.example/f?x=1&y=2" {
			first = f
		}
	}
	slices.Sort(feeds)
	if want := []string{`https://a.example/f?x=1&y=2|A & "b"|https://a.example/?a&b|News & <b>`, "https://b.example/|B||", "https://d.example/|Scraped||News & <b>",
		"https://e.example/|Json||News & <b>", "https://f.example/|Muted||News & <b>", "https://me:p%3Aw%40d@c.example/feed|Private||"}; !slices.Equal(feeds, want) {
		t.Errorf("feeds\n%s\nwant\n%s", strings.Join(feeds, "\n"), strings.Join(want, "\n"))
	}
	if len(folders) != 2 {
		t.Errorf("folders %v", folders)
	}
	byTitle := map[string]ArticleDetail{}
	for _, a := range allArticles(t, s, u.ID) {
		byTitle[a.Title] = must(s.Article(ctx, u.ID, a.ID))
	}
	a := byTitle["AT&T ’ Vec<T>"]
	if a.Author != "Ann & Co, Bob" || !a.Read || a.Starred || a.URL != "https://a.example/1?x=1&y=2" || a.ImageURL != "https://a.example/t.jpg" ||
		a.PublishedAt.Unix() != 1700000000 || a.Content != "<p>Hi <b>you</b></p>" {
		t.Errorf("%+v", a)
	}
	if n := count(t, s, "SELECT count(*) FROM articles WHERE read_at = 1700001000"); n != 1 {
		t.Error("when it was read got lost")
	}
	if a := byTitle["No id"]; a.Read || !a.Starred || a.ImageURL != "https://a.example/e.png" {
		t.Errorf("%+v", a)
	}
	if a := byTitle["The text is all there is"]; a.ImageURL != "https://a.example/first.png" {
		t.Errorf("%+v", a)
	}

	// What the feed itself says are the same articles, not new ones.
	items := []feed.Item{
		{GUID: "https://a.example/1?x=1&y=2", Title: "1"}, {GUID: "https://a.example/2?x=1&y=2", URL: "https://a.example/2?x=1&y=2", Title: "2"},
		{GUID: "https://a.example/wiki/日本", Title: "3"}, {GUID: long, Title: "4"}, {GUID: "0123456789abcdef0123456789abcdef01234567", Title: "5"}, {GUID: "untitled", Title: "6"},
	}
	noID := feed.Item{Title: "No id, no link", HTML: "only text"}
	noID.Clean()
	if n := save(t, s, first.ID, append(items, noID)...); n != 0 {
		t.Errorf("%d articles came back as new", n)
	}
	if got, err := importFile(t, s, u.ID, path); err != nil || got.Feeds+got.Articles+got.Updated != 0 {
		t.Errorf("the second time: %+v %v", got, err)
	}
}

// Some feeds have neither ids nor a page for each article. The link must not
// become the id of several of them.
func TestImportFreshRSSSharedLinks(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	sum := func(c string) string { return strings.Repeat(c, 40) }
	statements := append(slices.Clone(freshTables),
		`INSERT INTO feed (id, url, category, name) VALUES (1, 'https://a.example/', 1, 'A'), (2, 'https://b.example/', 1, 'B')`,
		`INSERT INTO entry (id, id_feed, guid, title, content, link, date, is_read, is_favorite) VALUES
			(1, 1, '`+sum("a")+`', 'Monday', 'a', 'https://a.example/status?a&amp;b', 1700000000, 1, 0),
			(2, 1, '`+sum("b")+`', 'Tuesday', 'b', 'https://a.example/status?a&amp;b', 1700000001, 0, 1),
			(3, 1, 'https://a.example/own', 'Has an id', 'c', 'https://a.example/own', 1700000002, 1, 0),
			(4, 1, '`+sum("c")+`', 'Has none', 'd', 'https://a.example/own', 1700000003, 0, 0),
			(5, 1, '`+sum("d")+`', 'Alone', 'e', 'https://a.example/alone', 1700000004, 0, 0),
			(6, 2, '`+sum("e")+`', 'Another feed', 'f', 'https://a.example/alone', 1700000005, 0, 0),
			(7, 2, 'Version 1.2', 'Version 1.2', '<p>Fixes a crash</p>', 'https://b.example/1.2', 1700000006, 0, 0)`)
	// Enough others in between that they are not in one batch.
	for i := range 3 {
		statements = append(statements, fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 300)
			INSERT INTO entry (id, id_feed, guid, title, content, link, date) SELECT %d+i, 2, 'n%[1]d-'||i, 'x', 'x', '', 1 FROM n`, 1000*(i+1)))
	}
	statements = append(statements, `INSERT INTO entry (id, id_feed, guid, title, content, link, date) VALUES (9999, 1, '`+sum("f")+`', 'Friday', 'g', 'https://a.example/status?a&amp;b', 1700000009)`)
	got, err := importFile(t, s, u.ID, makeDB(t, statements...))
	if err != nil || got.Articles != 908 || got.Updated+got.Skipped != 0 {
		t.Errorf("%+v %v", got, err)
	}
	var list []string
	for _, a := range allArticles(t, s, u.ID) {
		if a.Title != "x" {
			list = append(list, fmt.Sprintf("%s read=%v starred=%v", a.Title, a.Read, a.Starred))
		}
	}
	slices.Sort(list)
	if want := []string{"Alone read=false starred=false", "Another feed read=false starred=false", "Friday read=false starred=false", "Has an id read=true starred=false",
		"Has none read=false starred=false", "Monday read=true starred=false", "Tuesday read=false starred=true", "Version 1.2 read=false starred=false"}; !slices.Equal(list, want) {
		t.Errorf("got  %q\nwant %q", list, want)
	}
	if n := count(t, s, "SELECT count(*) FROM articles WHERE guid = 'https://a.example/alone'"); n != 2 {
		t.Errorf("%d articles have their link as id where that is safe", n)
	}

	// The feed gives these the same ids, so they do not come back as new ones.
	var one int64
	for _, f := range must(s.Feeds(ctx, u.ID)) {
		if f.URL == "https://a.example/" {
			one = f.ID
		}
	}
	var items []feed.Item
	for _, title := range []string{"Friday", "Tuesday", "Monday"} {
		items = append(items, feed.Item{GUID: feed.SharedLinkGUID("https://a.example/status?a&b", title), Title: title})
	}
	if n := save(t, s, one, items...); n != 0 {
		t.Errorf("%d articles came back as new", n)
	}
}

// Articles that share the title as well are all kept, also by the next fetch.
func TestImportFreshRSSSameTitles(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	sum := func(c string) string { return strings.Repeat(c, 40) }
	path := makeDB(t, append(slices.Clone(freshTables),
		`INSERT INTO feed (id, url, category, name) VALUES (1, 'https://a.example/', 1, 'A')`,
		`INSERT INTO entry (id, id_feed, guid, title, content, link, date) VALUES
			(1, 1, '`+sum("a")+`', 'All good &amp; well', 'first', 'https://a.example/', 1700000000),
			(2, 1, '`+sum("b")+`', 'All good  & well', 'second', 'https://a.example/', 1700000001),
			(3, 1, '`+sum("c")+`', 'https://a.example/', 'no title', 'https://a.example/', 1700000002),
			(4, 1, '`+sum("d")+`', 'https://a.example/', 'no title', 'https://a.example/', 1700000003)`)...)
	for _, want := range []int{4, 0} {
		if got, err := importFile(t, s, u.ID, path); err != nil || int(got.Articles) != want {
			t.Errorf("%+v %v, want %d articles", got, err, want)
		}
	}
	save(t, s, must(s.Feeds(ctx, u.ID))[0].ID,
		feed.Item{GUID: feed.SharedLinkGUID("https://a.example/", "All good & well"), URL: "https://a.example/", Title: "All good & well", HTML: "second"})
	if n := count(t, s, "SELECT count(*) FROM article_contents WHERE html = 'first'"); n != 1 {
		t.Error("the older article lost its text")
	}
}

// Versions before 1.28 have fewer columns, and no labels before 1.12.
func TestImportOldFreshRSS(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	path := makeDB(t, `CREATE TABLE category (id INTEGER PRIMARY KEY, name TEXT)`, `CREATE TABLE feed (id INTEGER PRIMARY KEY, url TEXT, category INT, name TEXT)`,
		`CREATE TABLE entry (id BIGINT PRIMARY KEY, guid TEXT, title TEXT, content TEXT, link TEXT, date INT, is_read INT, is_favorite INT, id_feed INT)`,
		`INSERT INTO feed VALUES (1, 'https://a.example/', 1, 'A')`, `INSERT INTO entry VALUES (1, '1', 'One', 'x', '', 1700000000, 1, 1, 1)`)
	if got, err := importFile(t, s, u.ID, path); err != nil || got.Articles != 1 || len(got.Notes) != 0 {
		t.Errorf("%+v %v", got, err)
	}
}

func TestImportHostileDatabase(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	without := func(table string) (out []string) {
		for _, stmt := range freshTables {
			if !strings.Contains(stmt, table+" (") && !strings.Contains(stmt, "INTO "+table) {
				out = append(out, stmt)
			}
		}
		return out
	}
	const row = `INSERT INTO entry (id, id_feed, guid, title, content, link, date) `
	aFeed := `INSERT INTO feed (id, url, category, name) VALUES (1, 'https://a.example/', 1, 'A')`
	for name, c := range map[string]struct {
		path string
		err  error
		got  counts
	}{
		"a server's own database": {path: makeDB(t, "CREATE TABLE meta (a)", "CREATE TABLE articles (id)"), err: userdata.ErrNotData},
		"a view that never ends": {path: makeDB(t, append(without("entry"), `CREATE VIEW entry AS WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n)
			SELECT i AS id, 'g' AS guid, 't' AS title, '' AS author, 'c' AS content, '' AS link, 1 AS date, 0 AS is_read, 0 AS is_favorite, 1 AS id_feed FROM n`)...), err: userdata.ErrNotData},
		"a column that is computed": {path: makeDB(t, append(without("entry"), `CREATE TABLE entry (id INT, guid TEXT, title TEXT, link TEXT, date INT, is_read INT, is_favorite INT, id_feed INT,
			content TEXT GENERATED ALWAYS AS (hex(zeroblob(400000000))))`)...), err: userdata.ErrNotData},
		"a virtual table": {path: makeDB(t, append(without("entry"), `CREATE VIRTUAL TABLE entry USING fts5(guid, title, content, link, date, is_read, is_favorite, id_feed)`)...), err: userdata.ErrNotData},
		"huge and odd values": {path: makeDB(t, append(slices.Clone(freshTables), aFeed,
			row+`VALUES (1, 1, 'huge', 'huge', zeroblob(30000000), '', 1), (2, 1, zeroblob(20000000), 'x', 'x', '', 1), (3, 1, x'ff00fe', x'ff', x'fffe', 'javascript:1', 'yesterday'),
				(4, 1, 'far', 'far', 'x', '', 9e18), (5, 'one', NULL, NULL, NULL, NULL, NULL), (6, 1, 'fine', 'fine', 'x', 'file:///etc/passwd', -5)`)...), got: counts{1, 5, 0, 1}},
	} {
		s, u := s, u
		if c.err == nil {
			u = newUser(t, s, name, false)
		}
		got, err := importFile(t, s, u.ID, c.path)
		if !errors.Is(err, c.err) || (counts{got.Feeds, got.Articles, got.Updated, got.Skipped}) != c.got {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	if len(must(s.Feeds(ctx, u.ID))) != 0 {
		t.Error("a refused file added something")
	}
	for _, link := range []string{"javascript", "file:"} {
		if n := count(t, s, "SELECT count(*) FROM articles WHERE url LIKE ?", link+"%"); n != 0 {
			t.Errorf("a %s link got in", link)
		}
	}
}

// Damaged files give an error or some articles, but never stop the server.
func TestImportDamagedDatabase(t *testing.T) {
	t.Parallel()
	statements := append(slices.Clone(freshTables), "BEGIN", `INSERT INTO feed (id, url, category, name) VALUES (1, 'https://a.example/', 1, 'A')`)
	for i := range 300 {
		statements = append(statements, fmt.Sprintf(`INSERT INTO entry (id, id_feed, guid, title, content, link, date) VALUES (%d, 1, 'g%[1]d', 't', '%s', '', 1700000000)`, i, strings.Repeat("word ", i*8)))
	}
	good, err := os.ReadFile(makeDB(t, append(statements, "COMMIT")...))
	check(t, err)
	rng := rand.New(rand.NewPCG(1, 2)) // always the same, so that a failure can be looked at
	path := filepath.Join(t.TempDir(), "x.sqlite")
	refused, read := 0, 0
	for i := range 400 {
		bad := slices.Clone(good)
		for range 1 + rng.IntN(20) {
			at := rng.IntN(len(bad))
			if i%2 == 0 { // where the structure of a page is
				at = rng.IntN(len(bad)/4096)*4096 + rng.IntN(60)
			}
			bad[at] = byte(rng.IntN(256))
		}
		if i%10 == 0 {
			bad = bad[:rng.IntN(len(bad))]
		}
		check(t, os.WriteFile(path, bad, 0o600))
		f, err := os.Open(path)
		check(t, err)
		src, err := OpenImport(f)
		if err == nil {
			if err = src.Check(); err == nil || i%3 == 0 { // the check is not the only line of defence
				for _, e := range src.Articles(func(int) {}) {
					if e != nil {
						err = e
					}
				}
			}
			src.Close()
		}
		f.Close()
		if err != nil {
			refused++
			var known userdata.FileError
			if !errors.As(err, &known) {
				t.Fatalf("round %d: %v", i, err)
			}
		} else {
			read++
		}
	}
	if t.Logf("%d refused, %d read", refused, read); refused < 50 || read < 50 {
		t.Error("this does not test much")
	}
}

func TestRemoveUploads(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "we[ird *")
	check(t, os.Mkdir(dir, 0o700))
	for _, name := range []string{"dailyrill-import-old.tmp", "dailyrill-import-new.tmp", "dailyrill.db", "import-1.tmp"} {
		check(t, os.WriteFile(filepath.Join(dir, name), nil, 0o600))
	}
	yesterday := time.Now().Add(-25 * time.Hour)
	check(t, os.Chtimes(filepath.Join(dir, "dailyrill-import-old.tmp"), yesterday, yesterday))
	left := func() (names []string) {
		for _, e := range must(os.ReadDir(dir)) {
			names = append(names, e.Name())
		}
		return names
	}
	RemoveUploads(dir, 24*time.Hour) // another server may be using the new one
	if got := left(); !slices.Equal(got, []string{"dailyrill-import-new.tmp", "dailyrill.db", "import-1.tmp"}) {
		t.Error(got)
	}
	RemoveUploads(dir, 0)
	if got := left(); !slices.Equal(got, []string{"dailyrill.db", "import-1.tmp"}) {
		t.Error(got)
	}
}
