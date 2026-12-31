package store

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"html"
	"iter"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
	"github.com/Kavinraja-G/DailyRill/internal/userdata"
)

// freshRSS reads the SQLite file that FreshRSS exports for one user. What it
// knows about that file comes from looking at such files.
//
// The file may come from anyone. Nothing in it is run: only plain columns of
// plain tables are read, and only up to a limit.
type freshRSS struct {
	db       *sql.DB
	folders  map[int64][]string // by category
	urls     map[int64]string   // by feed
	entries  int64
	feeds    string // queries
	articles string
	shared   map[sharedLink]bool
	titles   map[sharedLink]int // articles that share a link, by the id made from link and title
	scraped  []string
	muted    []string
	labels   int
}

// sharedLink is the link of several articles in a feed, as a checksum.
type sharedLink struct {
	feed int64
	link uint64
}

func openFreshRSS(path string) (_ *freshRSS, err error) {
	// "immutable" ignores a journal beside the file, and makes none.
	db, err := sql.Open("sqlite", fileURI(path, url.Values{"mode": {"ro"}, "immutable": {"1"},
		"_pragma": {"trusted_schema(0)", "cell_size_check(1)", "mmap_size(0)", "query_only(1)"}}.Encode()))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	f := &freshRSS{db: db, folders: map[int64][]string{}, urls: map[int64]string{}, shared: map[sharedLink]bool{}, titles: map[sharedLink]int{}}
	defer func() {
		if err != nil {
			db.Close()
		}
	}()
	// Older versions lack some columns, and a made-up file may have anything.
	columns := map[string]bool{}
	rows, err := db.Query(`SELECT t.name || '.' || c.name FROM pragma_table_list t JOIN pragma_table_xinfo(t.name) c
		WHERE t.schema = 'main' AND t.type = 'table' AND t.name IN ('category', 'feed', 'entry', 'tag') AND c.hidden = 0`)
	if _, err := collect(rows, err, func(sc scanner) (struct{}, error) {
		var name string
		err := sc.Scan(&name)
		columns[name] = true
		return struct{}{}, err
	}); err != nil {
		return nil, userdata.ErrNotData
	}
	for _, needed := range []string{"category.id", "category.name", "feed.id", "feed.url", "feed.category", "feed.name", "entry.guid", "entry.title",
		"entry.content", "entry.link", "entry.date", "entry.is_read", "entry.is_favorite", "entry.id_feed"} {
		if !columns[needed] {
			return nil, userdata.ErrNotData
		}
	}
	number := func(table, name string) string {
		if !columns[table+"."+name] {
			return "0"
		}
		return "COALESCE(CAST(" + name + " AS INTEGER), 0)"
	}
	// The size is known without reading the value.
	text := func(table, name string, most int) string {
		if !columns[table+"."+name] {
			return "''"
		}
		return fmt.Sprintf("COALESCE(CASE WHEN octet_length(%s) <= %d THEN CAST(%[1]s AS TEXT) END, '')", name, most)
	}
	if columns["tag.id"] {
		if err := db.QueryRow("SELECT count(*) FROM tag").Scan(&f.labels); err != nil {
			return nil, userdata.ErrDamaged
		}
	}
	if err := db.QueryRow("SELECT count(*) FROM entry").Scan(&f.entries); err != nil {
		return nil, userdata.ErrDamaged
	}
	rows, err = db.Query("SELECT id, " + text("category", "name", 1000) + " FROM category LIMIT 10000")
	if _, err := collect(rows, err, func(sc scanner) (struct{}, error) {
		var id int64
		var name string
		err := sc.Scan(&id, &name)
		if name = html.UnescapeString(name); id != 1 || name != "Uncategorized" { // feeds without a category
			f.folders[id] = []string{name}
		}
		return struct{}{}, err
	}); err != nil {
		return nil, userdata.ErrDamaged
	}
	link := text("entry", "link", 100_000)
	feedAndLink := number("entry", "id_feed") + ", " + link
	sharing := "SELECT " + feedAndLink + " FROM entry GROUP BY 1, 2 HAVING count(*) > 1 LIMIT 1000000"
	rows, err = db.Query(sharing)
	if _, err := collect(rows, err, func(sc scanner) (struct{}, error) {
		var id int64
		var link string
		err := sc.Scan(&id, &link)
		f.shared[shareOf(id, link)] = true
		return struct{}{}, err
	}); err != nil {
		return nil, userdata.ErrDamaged
	}
	rows, err = db.Query("SELECT " + feedAndLink + ", " + text("entry", "title", 100_000) + ", count(*) FROM entry WHERE (" + feedAndLink + ") IN (" + sharing + ") GROUP BY 1, 2, 3 LIMIT 1000000")
	if _, err := collect(rows, err, func(sc scanner) (struct{}, error) {
		var id int64
		var link, title string
		var n int
		err := sc.Scan(&id, &link, &title, &n)
		link = html.UnescapeString(link)
		f.titles[shareOf(id, sharedGUID(link, originalTitle(title, link)))] += n
		return struct{}{}, err
	}); err != nil {
		return nil, userdata.ErrDamaged
	}
	f.feeds = "SELECT id, " + strings.Join([]string{text("feed", "url", 10_000), text("feed", "website", 10_000), text("feed", "name", 10_000),
		number("feed", "category"), number("feed", "kind"), text("feed", "httpAuth", 10_000), number("feed", "ttl")}, ", ") + " FROM feed ORDER BY id"
	f.articles = "SELECT " + strings.Join([]string{number("entry", "id_feed"), text("entry", "guid", 10_000), text("entry", "title", 100_000), text("entry", "author", 100_000),
		text("entry", "content", 4<<20), link, number("entry", "date"), number("entry", "is_read"), number("entry", "is_favorite"),
		number("entry", "lastUserModified"), text("entry", "attributes", 1<<20)}, ", ") + " FROM entry ORDER BY rowid" // as they arrived
	return f, nil
}

func shareOf(feedID int64, link string) sharedLink {
	h := fnv.New64a()
	h.Write([]byte(link))
	return sharedLink{feedID, h.Sum64()}
}

func (f *freshRSS) Close() error { return f.db.Close() }

func (f *freshRSS) Check() error {
	// Problems with the structure come first and start like this. Others are
	// normal: FreshRSS keeps text in a column that is meant for numbers.
	var result string
	if err := f.db.QueryRow("PRAGMA quick_check(1)").Scan(&result); err != nil || strings.HasPrefix(result, "*** in database") {
		return userdata.ErrDamaged
	}
	return nil
}

func (f *freshRSS) Notes() (notes []string) {
	note := func(names []string, text string) {
		const most = 10
		if len(names) > most {
			names = append(names[:most:most], fmt.Sprintf("and %d more", len(names)-most))
		}
		if len(names) > 0 {
			notes = append(notes, text+": "+strings.Join(names, ", ")+".")
		}
	}
	note(f.scraped, "FreshRSS made these feeds from web pages. Their articles are here, but no new ones will come")
	note(f.muted, "These feeds were muted in FreshRSS. DailyRill cannot do that, so new articles will come")
	if f.labels > 0 {
		notes = append(notes, "Labels were left out, because DailyRill has none. The articles are here.")
	}
	return notes
}

func (f *freshRSS) Details() (info userdata.Info) {
	for _, path := range f.folders {
		info.Folders = append(info.Folders, path)
	}
	slices.SortFunc(info.Folders, slices.Compare)
	return info
}

func (f *freshRSS) Feeds() iter.Seq2[userdata.Feed, error] {
	return func(yield func(userdata.Feed, error) bool) {
		rows, err := f.db.Query(f.feeds)
		if err != nil {
			yield(userdata.Feed{}, userdata.ErrDamaged)
			return
		}
		defer rows.Close()
		for rows.Next() {
			one, err := f.feed(rows)
			if err != nil {
				err = userdata.ErrDamaged
			}
			if !yield(one, err) || err != nil {
				return
			}
		}
		if rows.Err() != nil {
			yield(userdata.Feed{}, userdata.ErrDamaged)
		}
	}
}

func (f *freshRSS) feed(sc scanner) (out userdata.Feed, err error) {
	var id, category, kind, ttl int64
	var auth string
	if err := sc.Scan(&id, &out.URL, &out.SiteURL, &out.CustomTitle, &category, &kind, &auth, &ttl); err != nil {
		return out, err
	}
	out.URL, out.SiteURL, out.CustomTitle = html.UnescapeString(out.URL), html.UnescapeString(out.SiteURL), html.UnescapeString(out.CustomTitle)
	if login, err := base64.StdEncoding.DecodeString(auth); err == nil && len(login) > 0 {
		if u, err := url.Parse(out.URL); err == nil {
			name, password, _ := strings.Cut(string(login), ":")
			u.User = url.UserPassword(name, password)
			out.URL = u.String()
		}
	}
	out.Folder = f.folders[category]
	f.urls[id] = out.URL
	if kind >= 10 && kind != 25 { // 25 is JSON Feed
		f.scraped = append(f.scraped, out.CustomTitle)
	} else if ttl < 0 {
		f.muted = append(f.muted, out.CustomTitle)
	}
	return out, nil
}

func (f *freshRSS) Articles(progress func(percent int)) iter.Seq2[userdata.Article, error] {
	return func(yield func(userdata.Article, error) bool) {
		rows, err := f.db.Query(f.articles)
		if err != nil {
			yield(userdata.Article{}, userdata.ErrDamaged)
			return
		}
		defer rows.Close()
		percent := 0
		for n := int64(1); rows.Next(); n++ {
			a, err := f.article(rows)
			if err != nil {
				yield(a, userdata.ErrDamaged)
				return
			}
			if !yield(a, nil) {
				return
			}
			if p := int(min(n*100/max(f.entries, 1), 100)); p != percent {
				percent = p
				progress(p)
			}
		}
		if rows.Err() != nil {
			yield(userdata.Article{}, userdata.ErrDamaged)
		}
	}
}

func (f *freshRSS) article(sc scanner) (a userdata.Article, err error) {
	var feedID, date, read, starred, changed int64
	var attributes string
	if err := sc.Scan(&feedID, &a.GUID, &a.Title, &a.Author, &a.HTML, &a.URL, &date, &read, &starred, &changed, &attributes); err != nil {
		return a, err
	}
	a.Feed, a.Read, a.Starred = f.urls[feedID], read != 0, starred != 0
	if date > 0 {
		a.PublishedAt = unix(date)
	}
	if a.Read && changed > 0 {
		a.ReadAt = unix(changed)
	}
	shared := f.shared[shareOf(feedID, a.URL)]
	a.URL = html.UnescapeString(a.URL)
	a.Title = originalTitle(a.Title, a.URL)
	given := html.UnescapeString(a.GUID)
	a.GUID = originalGUID(given, a.URL)
	if a.GUID == "" && a.URL != "" && shared {
		a.GUID = given
		// Those with the same title too keep the id they have. With the one that the feed
		// gets here, the next fetch would write the newest article over an older one.
		if id := sharedGUID(a.URL, a.Title); a.Title != "" && f.titles[shareOf(feedID, id)] == 1 {
			a.GUID = id
		}
	}
	var authors []string
	for _, name := range strings.Split(html.UnescapeString(a.Author), ";") {
		if name = strings.TrimSpace(name); name != "" {
			authors = append(authors, name)
		}
	}
	a.Author = strings.Join(authors, ", ")
	var extra struct {
		Thumbnail  struct{ URL string }
		Enclosures []struct{ URL, Type string }
	}
	if json.Unmarshal([]byte(attributes), &extra) == nil {
		a.ImageURL = html.UnescapeString(extra.Thumbnail.URL)
		for _, e := range extra.Enclosures {
			if a.ImageURL == "" && strings.HasPrefix(e.Type, "image/") {
				a.ImageURL = html.UnescapeString(e.URL)
			}
		}
	}
	return a, nil
}

// originalTitle undoes what FreshRSS does to titles.
func originalTitle(title, link string) string {
	// Many feeds escape titles once more than they should. FreshRSS shows them
	// like that, but we do not.
	title = html.UnescapeString(html.UnescapeString(title))
	if title == link {
		return "" // it had none
	}
	return title
}

// sharedGUID is the id that a feed without ids gets here for an article whose
// link others have too.
func sharedGUID(link, title string) string {
	it := feed.Item{URL: link, Title: title}
	if !it.Clean() || it.URL == "" {
		return ""
	}
	return feed.SharedLinkGUID(it.URL, it.Title)
}

// originalGUID undoes what FreshRSS does to the ids of articles, as far as the
// link tells. With another id, the article would come back as a new one with the
// next fetch. An empty id lets feed.Item.Clean choose the one that a feed without
// ids gets here.
func originalGUID(guid, link string) string {
	ascii := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r > unicode.MaxASCII {
				return -1
			}
			return r
		}, s)
	}
	switch decoded, _ := url.PathUnescape(link); {
	case len(guid) == 40 && strings.Trim(guid, "0123456789abcdef") == "" && !strings.Contains(link, guid):
		return "" // a checksum, made up because the feed has no ids
	case len(guid) >= 767 && strings.HasPrefix(link, guid):
		return link // cut off
	case link != "" && ascii(link) == guid:
		return link
	case decoded != "" && ascii(decoded) == guid:
		return decoded
	}
	return guid
}
