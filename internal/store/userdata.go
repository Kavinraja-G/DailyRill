package store

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
	"github.com/Kavinraja-G/DailyRill/internal/userdata"
)

const cleanupSetting = "remove_after_months"

// ExportUserData writes a file with everything of one user. Other requests go on
// meanwhile, so it reads in small steps and not from one point in time.
func (s *Store) ExportUserData(ctx context.Context, userID int64, w io.Writer, program string) error {
	info := userdata.Info{CreatedAt: time.Now().UTC().Truncate(time.Second), Program: program,
		Settings: map[string]json.RawMessage{}, Folders: [][]string{}}
	var stored string
	if err := s.r.QueryRowContext(ctx, "SELECT settings FROM users WHERE id = ?", userID).Scan(&stored); err != nil {
		return translate(err)
	}
	if err := json.Unmarshal([]byte(stored), &info.Settings); err != nil {
		return err
	}
	// Importing a file must never be what starts to remove articles somewhere.
	delete(info.Settings, cleanupSetting)

	folders, err := s.Folders(ctx, userID)
	if err != nil {
		return err
	}
	byID := map[int64]Folder{}
	for _, f := range folders {
		byID[f.ID] = f
	}
	pathOf := func(id *int64) (names []string) {
		for id != nil {
			f, ok := byID[*id]
			if !ok {
				break // deleted a moment ago
			}
			names = append(names, f.Name)
			id = f.ParentID
		}
		slices.Reverse(names)
		return names
	}
	for _, f := range folders {
		info.Folders = append(info.Folders, pathOf(&f.ID))
	}
	urls := map[int64]string{}
	rows, err := s.r.QueryContext(ctx, "SELECT id, url, site_url, feed_title, custom_title, folder_id FROM feeds WHERE user_id = ?", userID)
	feeds, err := collect(rows, err, func(sc scanner) (f userdata.Feed, err error) {
		var id int64
		var folder *int64
		err = sc.Scan(&id, &f.URL, &f.SiteURL, &f.Title, &f.CustomTitle, &folder)
		urls[id], f.Folder = f.URL, pathOf(folder)
		return f, err
	})
	if err != nil {
		return err
	}
	// Sorted here, because the databases do not agree on the order of text.
	slices.SortFunc(info.Folders, slices.Compare)
	slices.SortFunc(feeds, func(a, b userdata.Feed) int { return cmp.Compare(a.URL, b.URL) })
	return userdata.Write(w, info, feeds, s.userArticles(ctx, userID, urls))
}

// userArticles yields the user's articles, oldest first, and then the removed ones.
func (s *Store) userArticles(ctx context.Context, userID int64, urls map[int64]string) iter.Seq2[userdata.Article, error] {
	const maxBatchBytes = 2 << 20
	return func(yield func(userdata.Article, error) bool) {
		var published, id int64
		for published = -1 << 62; ; {
			// Taken out of the database first: whoever receives the file may be slow.
			var batch []userdata.Article
			rows, err := s.r.QueryContext(ctx, `SELECT a.id, a.published_at, a.feed_id, a.guid, a.url, a.title, a.author, a.image_url,
				a.is_read, a.read_at, a.is_starred, c.html FROM articles a JOIN article_contents c ON c.article_id = a.id
				WHERE a.user_id = ? AND (a.published_at, a.id) > (?, ?) ORDER BY a.published_at, a.id LIMIT 500`, userID, published, id)
			for size := 0; err == nil && size < maxBatchBytes && rows.Next(); {
				var a userdata.Article
				var feedID, readAt int64
				err = rows.Scan(&id, &published, &feedID, &a.GUID, &a.URL, &a.Title, &a.Author, &a.ImageURL, &a.Read, &readAt, &a.Starred, &a.HTML)
				a.Feed, a.PublishedAt = urls[feedID], unix(published)
				if a.Read && readAt > 0 {
					a.ReadAt = unix(readAt)
				}
				size += len(a.HTML)
				batch = append(batch, a)
			}
			if rows != nil {
				rows.Close()
				if err == nil {
					err = rows.Err()
				}
			}
			if err != nil {
				yield(userdata.Article{}, err)
				return
			}
			if len(batch) == 0 {
				break
			}
			for _, a := range batch {
				// Without a feed it was followed after the list of feeds was written.
				if a.Feed != "" && !yield(a, nil) {
					return
				}
			}
		}
		rows, err := s.r.QueryContext(ctx, "SELECT feed_id, guid FROM removed_articles WHERE user_id = ?", userID)
		removed, err := collect(rows, err, func(sc scanner) (a userdata.Article, err error) {
			var feedID int64
			err = sc.Scan(&feedID, &a.GUID)
			a.Feed, a.Removed = urls[feedID], true
			return a, err
		})
		if err != nil {
			yield(userdata.Article{}, err)
			return
		}
		slices.SortFunc(removed, func(a, b userdata.Article) int {
			return cmp.Or(cmp.Compare(a.Feed, b.Feed), cmp.Compare(a.GUID, b.GUID))
		})
		for _, a := range removed {
			if a.Feed != "" && !yield(a, nil) {
				return
			}
		}
	}
}

// Imported says what an export added.
type Imported struct {
	Feeds    int `json:"feeds_added"`
	Articles int `json:"articles_added"`
	Updated  int `json:"articles_updated"` // now also read or starred here
	Skipped  int `json:"skipped"`          // not usable
	// Notes say in plain English what could not be taken over.
	Notes []string `json:"notes"`
}

// ImportSource is a file that someone wants to import.
type ImportSource interface {
	// Check reads the whole file, so that a damaged one is noticed early.
	Check() error
	Details() userdata.Info
	Feeds() iter.Seq2[userdata.Feed, error]
	Articles(progress func(percent int)) iter.Seq2[userdata.Article, error]
	// Notes are known once the feeds have been read.
	Notes() []string
	Close() error
}

// ImportPattern names the files that hold an upload.
const ImportPattern = "dailyrill-import-*.tmp"

// RemoveUploads clears away what a crash left behind. Where another server may
// be using the same folder, only files that have not changed for long are safe.
func RemoveUploads(dir string, unchangedFor time.Duration) {
	names, _ := fs.Glob(os.DirFS(dir), ImportPattern)
	for _, name := range names {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) >= unchangedFor {
			os.Remove(path)
		}
	}
}

// OpenImport recognises what kind of file this is.
func OpenImport(f *os.File) (ImportSource, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	head := make([]byte, 16)
	if _, err := f.ReadAt(head, 0); err == nil && string(head) == "SQLite format 3\x00" {
		return openFreshRSS(f.Name())
	}
	return userdata.Open(f, info.Size())
}

// ImportUserData adds what is in a file to what a user has. Nothing is removed,
// and an article that is read or starred on either side stays so. It works in
// small steps. If it is interrupted, importing the file again does the rest.
func (s *Store) ImportUserData(ctx context.Context, userID int64, f ImportSource, progress func(percent int)) (out Imported, err error) {
	if err := f.Check(); err != nil {
		return out, err
	}
	if err := s.adoptSettings(ctx, userID, f.Details().Settings); err != nil {
		return out, err
	}
	feeds, err := s.loadFeeds(ctx, userID, f, &out)
	if err != nil {
		return out, err
	}
	out.Notes = append([]string{}, f.Notes()...)
	for batch, err := range batches(f.Articles(progress)) {
		if err != nil {
			return out, err
		}
		if err := s.loadArticles(ctx, userID, feeds, batch, &out); err != nil {
			return out, err
		}
	}
	return out, s.QueueFeeds(ctx, userID, 0) // for what is new since the file was made
}

// batches groups what seq yields, a limited number and amount of text at a
// time. What came before an error is still used.
func batches[T interface{ Size() int }](seq iter.Seq2[T, error]) iter.Seq2[[]T, error] {
	return func(yield func([]T, error) bool) {
		var batch []T
		size := 0
		for v, err := range seq {
			if err != nil {
				if len(batch) == 0 || yield(batch, nil) {
					yield(nil, err)
				}
				return
			}
			batch, size = append(batch, v), size+v.Size()
			if len(batch) == loadBatch || size >= loadBatchText {
				if !yield(batch, nil) {
					return
				}
				batch, size = nil, 0
			}
		}
		if len(batch) > 0 {
			yield(batch, nil)
		}
	}
}

// adoptSettings takes over the settings that the user has not chosen here.
func (s *Store) adoptSettings(ctx context.Context, userID int64, from map[string]json.RawMessage) error {
	return s.write(ctx, func(tx *txn) error {
		var stored string
		if err := tx.QueryRowContext(ctx, "SELECT settings FROM users WHERE id = ?", userID).Scan(&stored); err != nil {
			return err
		}
		current, err := parseSettings(stored)
		if err != nil {
			return err
		}
		all := map[string]json.RawMessage{}
		if err := json.Unmarshal([]byte(stored), &all); err != nil {
			return err
		}
		before := len(all)
		known := map[string]json.RawMessage{}
		if err := json.Unmarshal([]byte(asJSON(defaultSettings)), &known); err != nil {
			return err
		}
		for name := range known {
			value, given := from[name]
			if _, chosen := all[name]; !given || chosen || name == cleanupSetting {
				continue
			}
			one, err := json.Marshal(map[string]json.RawMessage{name: value})
			if err != nil {
				continue
			}
			if next, err := current.with(one); err == nil { // or it is from another version
				current, all[name] = next, value
			}
		}
		if len(all) == before {
			return nil
		}
		merged, err := json.Marshal(all)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE users SET settings = ? WHERE id = ?", string(merged), userID)
		return err
	})
}

const (
	loadBatch      = 500
	loadBatchText  = 4 << 20
	maxFeeds       = 50_000
	maxFeedText    = 20 << 20 // of addresses, which stay in memory during an import
	maxFolderDepth = 32
	maxNameRunes   = 1000
)

// loadFeeds adds folders and feeds, and returns the ids of all feeds in the
// file by their address in the file.
func (s *Store) loadFeeds(ctx context.Context, userID int64, f ImportSource, out *Imported) (map[string]int64, error) {
	for names := range slices.Chunk(f.Details().Folders, loadBatch) {
		if err := s.write(ctx, func(tx *txn) error {
			folders := folderFinder{tx, userID, map[string]*int64{}}
			for _, path := range names {
				if _, err := folders.find(ctx, path); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	ids := map[string]int64{}
	total, remembered := 0, 0
	for feeds, err := range batches(f.Feeds()) {
		if err != nil {
			return nil, err
		}
		if total += len(feeds); total > maxFeeds {
			return nil, userdata.ErrTooMany
		}
		if err := s.write(ctx, func(tx *txn) error {
			folders := folderFinder{tx, userID, map[string]*int64{}}
			for _, in := range feeds {
				address, err := feed.CleanURL(CleanText(in.URL))
				if err != nil {
					out.Skipped++
					continue
				}
				var id int64
				err = translate(tx.QueryRowContext(ctx, "SELECT id FROM feeds WHERE user_id = ? AND url = ?", userID, address).Scan(&id))
				if errors.Is(err, ErrNotFound) {
					var parent *int64
					if parent, err = folders.find(ctx, in.Folder); err != nil {
						return err
					}
					// Not due yet, or fetching it would get in the way of loading its articles.
					id, err = insertFeed(ctx, tx, userID, address, feed.CleanLink(in.SiteURL), truncate(in.CustomTitle, maxNameRunes), parent, time.Now().Add(time.Hour).Unix())
					if err == nil {
						_, err = tx.ExecContext(ctx, "UPDATE feeds SET feed_title = ? WHERE id = ?", truncate(in.Title, maxNameRunes), id)
					}
					out.Feeds++
				}
				if err != nil {
					return err
				}
				ids[in.URL] = id // one that was here stays in its folder and keeps its name
				if remembered += len(in.URL); remembered > maxFeedText {
					return userdata.ErrTooMany
				}
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// folderFinder finds or makes the folders of one user.
type folderFinder struct {
	tx    *txn
	user  int64
	known map[string]*int64 // by path
}

func (f folderFinder) find(ctx context.Context, names []string) (id *int64, err error) {
	path := ""
	for _, name := range names[:min(len(names), maxFolderDepth)] {
		if name = truncate(strings.TrimSpace(CleanText(name)), maxNameRunes); name == "" {
			name = "Untitled"
		}
		path += "\x00" + name
		if f.known[path] == nil {
			folder, err := folderNamed(ctx, f.tx, f.user, name, id)
			if err != nil {
				return nil, err
			}
			f.known[path] = &folder.ID
		}
		id = f.known[path]
	}
	return id, nil
}

// incoming is one article on its way into the database. The JSON is for the
// database, which takes a whole batch as one value: over a network that is many
// times faster than one statement for each.
type incoming struct {
	N         int    `json:"n"` // its place in the batch
	ID        int64  `json:"id,omitempty"`
	Feed      int64  `json:"feed"`
	GUID      string `json:"guid"`
	Published int64  `json:"published"`
	Read      int64  `json:"read"`
	ReadAt    int64  `json:"read_at"`
	Starred   int64  `json:"starred"`
	Hash      int64  `json:"hash"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	Author    string `json:"author"`
	Excerpt   string `json:"excerpt"`
	Image     string `json:"image"`

	html  string
	words []string
	gone  bool // removed where the file comes from
}

type articleKey struct {
	feed int64
	guid string
}

func (a *incoming) key() articleKey { return articleKey{a.Feed, a.GUID} }

var largeArticle sync.Mutex

// clean handles large articles one at a time, because that takes many times
// their size in memory.
func clean(it *feed.Item) bool {
	if len(it.HTML) > 100_000 {
		largeArticle.Lock()
		defer largeArticle.Unlock()
	}
	return it.Clean()
}

// prepare does the slow part, which needs no database.
func prepare(list []userdata.Article, feeds map[string]int64, pg bool) (ready []*incoming, skipped int) {
	now := time.Now()
	all := make([]*incoming, len(list))
	var wg sync.WaitGroup
	next := make(chan int)
	for range min(4, runtime.GOMAXPROCS(0)) { // others want to read meanwhile
		wg.Go(func() {
			for i := range next {
				in := &list[i]
				feedID, ok := feeds[in.Feed]
				it := feed.Item{GUID: CleanText(in.GUID), URL: CleanText(in.URL), Title: CleanText(in.Title), Author: CleanText(in.Author),
					ImageURL: CleanText(in.ImageURL), HTML: CleanText(in.HTML)}
				if !ok || !clean(&it) {
					continue
				}
				a := &incoming{Feed: feedID, GUID: it.GUID, gone: in.Removed, Starred: number(in.Starred), Hash: contentHash(&it), URL: it.URL,
					Title: it.Title, Author: it.Author, Excerpt: truncate(it.Text, excerptRunes), Image: it.ImageURL, html: it.HTML}
				past := func(t time.Time) int64 {
					if t.IsZero() || t.After(now) || t.Unix() < 0 {
						t = now
					}
					return t.Unix()
				}
				a.Published = past(in.PublishedAt)
				if in.Read {
					a.Read, a.ReadAt = 1, past(in.ReadAt)
				}
				if !a.gone {
					a.words = indexWords(&it, pg)
				}
				all[i] = a
			}
		})
	}
	for i := range list {
		next <- i
	}
	close(next)
	wg.Wait()
	seen := map[articleKey]bool{}
	for _, a := range all {
		if a == nil || seen[a.key()] {
			skipped++
			continue
		}
		seen[a.key()] = true
		a.N = len(ready)
		ready = append(ready, a)
	}
	return ready, skipped
}

func (s *Store) loadArticles(ctx context.Context, userID int64, feeds map[string]int64, list []userdata.Article, out *Imported) error {
	batch, skipped := prepare(list, feeds, s.w.pg)
	if len(batch) == 0 {
		out.Skipped += skipped
		return nil
	}
	type key struct {
		N    int    `json:"n"`
		Feed int64  `json:"feed"`
		GUID string `json:"guid"`
	}
	keys := make([]key, len(batch))
	for i, a := range batch {
		keys[i] = key{a.N, a.Feed, a.GUID}
	}
	var added, updated int
	err := s.write(ctx, func(tx *txn) error {
		added, updated = 0, 0
		// A feed may have been unfollowed since.
		rows, err := tx.QueryContext(ctx, "SELECT id FROM feeds WHERE user_id = ?", userID)
		own, err := collect(rows, err, func(sc scanner) (v int64, err error) { return v, sc.Scan(&v) })
		if err != nil {
			return err
		}
		mine := map[int64]bool{}
		for _, id := range own {
			mine[id] = true
		}
		type state struct{ id, read, starred int64 }
		find := func(what, table string) (map[int]state, error) {
			same := "x.feed_id = CAST(v.value->>'feed' AS BIGINT) AND x.guid = v.value->>'guid'"
			if tx.pg {
				same += " AND md5(x.guid) = md5(v.value->>'guid')" // its index
			}
			found := map[int]state{}
			rows, err := tx.QueryContext(ctx, "SELECT CAST(v.value->>'n' AS BIGINT), "+what+" FROM "+tx.jsonRows()+" CROSS JOIN "+table+" x WHERE "+same, asJSON(keys))
			_, err = collect(rows, err, func(sc scanner) (struct{}, error) {
				var n int
				var st state
				err := sc.Scan(&n, &st.id, &st.read, &st.starred)
				found[n] = st
				return struct{}{}, err
			})
			return found, err
		}
		have, err := find("x.id, x.is_read, x.is_starred", "articles")
		if err != nil {
			return err
		}
		removed, err := find("x.article_id, 0, 0", "removed_articles")
		if err != nil {
			return err
		}
		var fresh, back, forget, gone []*incoming
		changed := map[int64]*incoming{}
		for _, a := range batch {
			old, exists := have[a.N]
			grave, wasRemoved := removed[a.N]
			switch {
			case !mine[a.Feed]:
			case exists:
				if !a.gone && (a.Read > old.read || a.Starred > old.starred) {
					changed[old.id] = a
				}
			case a.gone:
				if !wasRemoved {
					gone = append(gone, a)
				}
			case wasRemoved && grave.id > 0:
				a.ID = grave.id // clients that sync may know it by that
				back, forget = append(back, a), append(forget, a)
			case wasRemoved:
				forget = append(forget, a)
				fallthrough
			default:
				fresh = append(fresh, a)
			}
		}
		if len(gone) > 0 {
			// These never had an id here, so there is nothing to tell syncing clients.
			if _, err := tx.ExecContext(ctx, `INSERT INTO removed_articles (feed_id, guid, user_id, article_id, change_seq, seen_at)
				SELECT CAST(v.value->>'feed' AS BIGINT), v.value->>'guid', CAST(? AS BIGINT), 0, -1, CAST(? AS BIGINT) FROM `+tx.jsonRows(),
				userID, time.Now().Unix(), asJSON(gone)); err != nil {
				return err
			}
		}
		if len(fresh)+len(back)+len(changed) == 0 {
			return nil
		}
		seq, err := nextSeq(ctx, tx)
		if err != nil {
			return err
		}
		for id, a := range changed {
			if _, err := tx.ExecContext(ctx, `UPDATE articles SET read_at = CASE WHEN is_read = 0 THEN CAST(? AS BIGINT) ELSE read_at END,
				is_read = CASE WHEN ? = 1 THEN 1 ELSE is_read END, is_starred = CASE WHEN ? = 1 THEN 1 ELSE is_starred END, change_seq = ? WHERE id = ?`,
				a.ReadAt, a.Read, a.Starred, seq, id); err != nil {
				return err
			}
		}
		if len(forget) > 0 {
			match := "(feed_id, guid) IN (SELECT CAST(v.value->>'feed' AS BIGINT), v.value->>'guid' FROM " + tx.jsonRows() + ")"
			args := []any{asJSON(forget)}
			if tx.pg {
				match, args = match+" AND (feed_id, md5(guid)) IN (SELECT CAST(v.value->>'feed' AS BIGINT), md5(v.value->>'guid') FROM "+tx.jsonRows()+")", append(args, args[0])
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM removed_articles WHERE "+match, args...); err != nil {
				return err
			}
		}
		for _, group := range [][]*incoming{fresh, back} {
			if err := insertBatch(ctx, tx, userID, seq, group); err != nil {
				return err
			}
		}
		added, updated = len(fresh)+len(back), len(changed)
		return nil
	})
	if err == nil {
		out.Articles, out.Updated, out.Skipped = out.Articles+added, out.Updated+updated, out.Skipped+skipped
	}
	return err
}

// insertBatch adds new articles in their order. All or none have an id already.
func insertBatch(ctx context.Context, tx *txn, userID, seq int64, list []*incoming) error {
	if len(list) == 0 {
		return nil
	}
	column := func(name string) string { return "CAST(v.value->>'" + name + "' AS BIGINT)" }
	idColumn, idValue, override := "", "", ""
	if list[0].ID != 0 {
		idColumn, idValue = "id, ", column("id")+", "
		if tx.pg {
			override = " OVERRIDING SYSTEM VALUE"
		}
	}
	byKey := make(map[articleKey]*incoming, len(list))
	for _, a := range list {
		byKey[a.key()] = a
	}
	rows, err := tx.QueryContext(ctx, "INSERT INTO articles ("+idColumn+`user_id, feed_id, published_at, is_read, is_starred, read_at, change_seq,
			content_hash, guid, url, title, author, excerpt, image_url)`+override+" SELECT "+idValue+"CAST(? AS BIGINT), "+column("feed")+", "+column("published")+
		", "+column("read")+", "+column("starred")+", "+column("read_at")+", CAST(? AS BIGINT), "+column("hash")+
		", v.value->>'guid', v.value->>'url', v.value->>'title', v.value->>'author', v.value->>'excerpt', v.value->>'image' FROM "+tx.jsonRows()+
		" ORDER BY "+column("n")+" RETURNING id, feed_id, guid", userID, seq, asJSON(list))
	if _, err := collect(rows, err, func(sc scanner) (struct{}, error) {
		var id int64
		var k articleKey
		if err := sc.Scan(&id, &k.feed, &k.guid); err != nil {
			return struct{}{}, err
		}
		byKey[k].ID = id
		return struct{}{}, nil
	}); err != nil {
		return err
	}
	type text struct {
		ID    int64    `json:"id"`
		HTML  string   `json:"html,omitempty"`
		Words []string `json:"words,omitempty"`
	}
	html, words := make([]text, len(list)), make([]text, len(list))
	for i, a := range list {
		html[i], words[i] = text{ID: a.ID, HTML: a.html}, text{ID: a.ID, Words: a.words}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO article_contents (article_id, html) SELECT "+column("id")+", COALESCE(v.value->>'html', '') FROM "+tx.jsonRows(), asJSON(html)); err != nil {
		return err
	}
	return indexBatch(ctx, tx, asJSON(words))
}

// asJSON is for values without errors, and keeps HTML as it is.
func asJSON(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return b.String()
}
