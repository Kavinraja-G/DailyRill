package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"iter"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/Kavinraja-G/DailyRill/internal/userdata"
)

// freshRSS reads the SQLite file that FreshRSS exports for one user. What it
// knows about that file comes from looking at such files.
//
// The file may come from anyone. Nothing in it is run: only plain columns of
// plain tables are read, and only up to a limit.
type freshRSS struct {
	db      *sql.DB
	folders map[int64][]string // by category
	feeds   []userdata.Feed
	urls    map[int64]string // by feed
	entries int64
	query   string
	notes   []string
}

func openFreshRSS(path string) (_ *freshRSS, err error) {
	// "immutable" ignores a journal beside the file, and makes none.
	db, err := sql.Open("sqlite", fileURI(path, url.Values{"mode": {"ro"}, "immutable": {"1"},
		"_pragma": {"trusted_schema(0)", "cell_size_check(1)", "mmap_size(0)", "query_only(1)"}}.Encode()))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	f := &freshRSS{db: db, folders: map[int64][]string{}, urls: map[int64]string{}}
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
	if err := f.readFeeds(number, text); err != nil {
		return nil, userdata.ErrDamaged
	}
	if columns["tag.id"] {
		var labels int
		if err := db.QueryRow("SELECT count(*) FROM tag").Scan(&labels); err != nil {
			return nil, userdata.ErrDamaged
		}
		if labels > 0 {
			f.notes = append(f.notes, "Labels were left out, because DailyRill has none. The articles are here.")
		}
	}
	if err := db.QueryRow("SELECT count(*) FROM entry").Scan(&f.entries); err != nil {
		return nil, userdata.ErrDamaged
	}
	f.query = "SELECT " + strings.Join([]string{number("entry", "id_feed"), text("entry", "guid", 10_000), text("entry", "title", 100_000), text("entry", "author", 100_000),
		text("entry", "content", 4<<20), text("entry", "link", 100_000), number("entry", "date"), number("entry", "is_read"), number("entry", "is_favorite"),
		number("entry", "lastUserModified"), text("entry", "attributes", 1<<20)}, ", ") + " FROM entry ORDER BY rowid" // as they arrived
	return f, nil
}

func (f *freshRSS) readFeeds(number func(table, name string) string, text func(table, name string, most int) string) error {
	rows, err := f.db.Query("SELECT id, " + text("category", "name", 10_000) + " FROM category LIMIT 10000")
	if _, err := collect(rows, err, func(sc scanner) (struct{}, error) {
		var id int64
		var name string
		err := sc.Scan(&id, &name)
		if name = html.UnescapeString(name); id != 1 || name != "Uncategorized" { // feeds without a category
			f.folders[id] = []string{name}
		}
		return struct{}{}, err
	}); err != nil {
		return err
	}
	var scraped, muted []string
	rows, err = f.db.Query("SELECT id, " + strings.Join([]string{text("feed", "url", 100_000), text("feed", "website", 100_000), text("feed", "name", 10_000),
		number("feed", "category"), number("feed", "kind"), text("feed", "httpAuth", 10_000), number("feed", "ttl")}, ", ") +
		fmt.Sprintf(" FROM feed ORDER BY id LIMIT %d", maxFeeds+1))
	f.feeds, err = collect(rows, err, func(sc scanner) (out userdata.Feed, err error) {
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
			scraped = append(scraped, out.CustomTitle)
		} else if ttl < 0 {
			muted = append(muted, out.CustomTitle)
		}
		return out, nil
	})
	f.note(scraped, "FreshRSS made these feeds from web pages. Their articles are here, but no new ones will come")
	f.note(muted, "These feeds were muted in FreshRSS. DailyRill cannot do that, so new articles will come")
	return err
}

func (f *freshRSS) note(names []string, text string) {
	if len(names) == 0 {
		return
	}
	more := ""
	if len(names) > 10 {
		names, more = names[:10], fmt.Sprintf(" and %d more", len(names)-10)
	}
	f.notes = append(f.notes, text+": "+strings.Join(names, ", ")+more+".")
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

func (f *freshRSS) Notes() []string { return f.notes }

func (f *freshRSS) Details() (info userdata.Info) {
	for _, path := range f.folders {
		info.Folders = append(info.Folders, path)
	}
	slices.SortFunc(info.Folders, slices.Compare)
	return info
}

func (f *freshRSS) Feeds() iter.Seq2[userdata.Feed, error] {
	return func(yield func(userdata.Feed, error) bool) {
		for _, one := range f.feeds {
			if !yield(one, nil) {
				return
			}
		}
	}
}

func (f *freshRSS) Articles(progress func(percent int)) iter.Seq2[userdata.Article, error] {
	return func(yield func(userdata.Article, error) bool) {
		rows, err := f.db.QueryContext(context.Background(), f.query)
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
	a.URL = html.UnescapeString(a.URL)
	// Many feeds escape titles once more than they should. FreshRSS shows them
	// like that, but we do not.
	a.Title = html.UnescapeString(html.UnescapeString(a.Title))
	guid := html.UnescapeString(a.GUID)
	if a.Title == a.URL || a.Title == guid {
		a.Title = "" // it had none
	}
	a.GUID = originalGUID(guid, a.URL)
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
