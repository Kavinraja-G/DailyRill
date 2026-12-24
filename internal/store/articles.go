package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"strings"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
)

type Article struct {
	ID          int64     `json:"id"`
	FeedID      int64     `json:"feed_id"`
	URL         string    `json:"url"`
	Title       string    `json:"title"`
	Author      string    `json:"author"`
	Excerpt     string    `json:"excerpt"`
	ImageURL    string    `json:"image_url"`
	PublishedAt time.Time `json:"published_at"`
	Read        bool      `json:"read"`
	Starred     bool      `json:"starred"`
}

type ArticleDetail struct {
	Article
	Content string `json:"content"`
}

var ErrBadCursor = errors.New("the cursor is not valid")

const articleCols = "a.id, a.feed_id, a.url, a.title, a.author, a.excerpt, a.image_url, a.published_at, a.is_read, a.is_starred"

func (a *Article) fields(published *int64) []any {
	return []any{&a.ID, &a.FeedID, &a.URL, &a.Title, &a.Author, &a.Excerpt, &a.ImageURL, published, &a.Read, &a.Starred}
}

func scanArticle(sc scanner) (a Article, err error) {
	var published int64
	err = sc.Scan(a.fields(&published)...)
	a.PublishedAt = unix(published)
	return a, translate(err)
}

type ArticleQuery struct {
	FeedID, FolderID int64 // 0 = any; FolderID includes subfolders
	Unread, Starred  bool
	Search           string
	Oldest           bool
	Cursor           string
	Limit            int
}

// Articles returns one page and the cursor of the next, empty on the last page.
func (s *Store) Articles(ctx context.Context, userID int64, q ArticleQuery) ([]Article, string, error) {
	var curA, curB int64
	if q.Cursor != "" {
		if err := parseCursor(q.Cursor, &curA, &curB); err != nil {
			return nil, "", err
		}
	}
	cmp, dir := "<", "DESC"
	if q.Oldest {
		cmp, dir = ">", "ASC"
	}
	filter := ""
	if q.Unread {
		filter += " AND a.is_read = 0"
	}
	if q.Starred {
		filter += " AND a.is_starred = 1"
	}
	page, pageArgs := "", []any{}
	if q.Cursor != "" {
		page, pageArgs = fmt.Sprintf(" AND (a.published_at, a.id) %s (?, ?)", cmp), []any{curA, curB}
	}
	order := fmt.Sprintf(" ORDER BY a.published_at %s, a.id %s LIMIT %d", dir, dir, q.Limit+1)

	var feeds string // JSON list of feed ids, when limited to some feeds
	if q.FeedID != 0 || q.FolderID != 0 {
		ids, err := s.scopeFeeds(ctx, s.r, userID, q.FeedID, q.FolderID)
		if err != nil {
			return nil, "", err
		}
		feeds = ids
	}

	var query string
	var args []any
	search := ftsQuery(q.Search)
	switch {
	case q.Search != "" && search == "":
		return []Article{}, "", nil
	case search != "":
		// Ordered by id (arrival), which the search index can stream. Ordering by
		// date would mean loading every match of a common word first.
		query, args = "SELECT "+articleCols+` FROM article_search JOIN articles a ON a.id = article_search.rowid
			WHERE article_search MATCH ? AND a.user_id = ?`+filter, []any{search, userID}
		if feeds != "" {
			query += " AND a.feed_id IN (SELECT value FROM json_each(?))"
			args = append(args, feeds)
		}
		if q.Cursor != "" {
			query += fmt.Sprintf(" AND article_search.rowid %s ?", cmp)
			args = append(args, curB)
		}
		query += fmt.Sprintf(" ORDER BY article_search.rowid %s LIMIT %d", dir, q.Limit+1)
	case feeds != "":
		// Take one page from each feed's index and merge, so cost depends on the
		// number of feeds and not on how many articles they hold.
		query = "SELECT " + articleCols + ` FROM json_each(?) f CROSS JOIN articles a WHERE a.id IN (
			SELECT a.id FROM articles a WHERE a.feed_id = f.value` + filter + page + order + ")" + order
		args = append([]any{feeds}, pageArgs...)
	default:
		query = "SELECT " + articleCols + " FROM articles a WHERE a.user_id = ?" + filter + page + order
		args = append([]any{userID}, pageArgs...)
	}
	rows, err := s.r.QueryContext(ctx, query, args...)
	list, err := collect(rows, err, scanArticle)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(list) > q.Limit {
		list = list[:q.Limit]
		last := list[len(list)-1]
		next = formatCursor(last.PublishedAt.Unix(), last.ID)
	}
	return list, next, nil
}

// MaxArticleID returns the newest article id handed out so far. Read it before
// listing articles, so that marking up to it never covers one not yet shown.
func (s *Store) MaxArticleID(ctx context.Context) (id int64, err error) {
	err = s.r.QueryRowContext(ctx, "SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'articles'), 0)").Scan(&id)
	return id, err
}

func formatCursor(a, b int64) string { return fmt.Sprintf("%d.%d", a, b) }

func parseCursor(s string, a, b *int64) error {
	var rest string
	if n, _ := fmt.Sscanf(s+" ", "%d.%d%1s", a, b, &rest); n != 2 || s != formatCursor(*a, *b) {
		return ErrBadCursor
	}
	return nil
}

type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// scopeFeeds returns the user's feed ids in a feed or folder tree as JSON.
func (s *Store) scopeFeeds(ctx context.Context, db querier, userID, feedID, folderID int64) (ids string, err error) {
	if feedID != 0 {
		err = db.QueryRowContext(ctx, "SELECT json_array(id) FROM feeds WHERE id = ? AND user_id = ?", feedID, userID).Scan(&ids)
		return ids, translate(err)
	}
	var found bool
	err = db.QueryRowContext(ctx, `WITH RECURSIVE tree(id) AS (
			SELECT id FROM folders WHERE id = ? AND user_id = ?
			UNION SELECT c.id FROM folders c JOIN tree ON c.parent_id = tree.id)
		SELECT EXISTS (SELECT 1 FROM tree), (SELECT json_group_array(id) FROM feeds WHERE folder_id IN tree)`,
		folderID, userID).Scan(&found, &ids)
	if err == nil && !found {
		err = ErrNotFound
	}
	return ids, err
}

// ftsQuery quotes each word, so nothing the user types is search syntax. The
// last word also matches as a prefix, which suits search-as-you-type.
func ftsQuery(s string) string {
	words := strings.Fields(strings.NewReplacer(`"`, " ", "\x00", " ").Replace(s))
	if len(words) == 0 {
		return ""
	}
	return `"` + strings.Join(words, `" "`) + `"*`
}

func (s *Store) Article(ctx context.Context, userID, id int64) (d ArticleDetail, err error) {
	var published int64
	err = s.r.QueryRowContext(ctx, "SELECT "+articleCols+`, c.html FROM articles a JOIN article_contents c ON c.article_id = a.id
		WHERE a.id = ? AND a.user_id = ?`, id, userID).Scan(append(d.fields(&published), &d.Content)...)
	d.PublishedAt = unix(published)
	return d, translate(err)
}

func (s *Store) UpdateArticle(ctx context.Context, userID, id int64, read, starred *bool) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		seq, err := nextSeq(ctx, tx)
		if err != nil {
			return err
		}
		return mustAffect(tx.ExecContext(ctx, `UPDATE articles SET is_read = COALESCE(?, is_read),
			is_starred = COALESCE(?, is_starred), change_seq = ? WHERE id = ? AND user_id = ?`, read, starred, seq, id, userID))
	})
}

// markBatch keeps each write short, so that others get their turn in between.
const markBatch = 5000

// MarkRead marks unread articles up to maxID read, in one feed, one folder tree
// or everywhere. If it is interrupted, what it has marked so far stays marked.
func (s *Store) MarkRead(ctx context.Context, userID, feedID, folderID, maxID int64) (total int64, err error) {
	// The user's index covers everything; a few feeds are found faster through
	// theirs, and "+" keeps SQLite from choosing the former for the latter.
	scope, args := "user_id = ?", []any{userID}
	if feedID != 0 || folderID != 0 {
		feeds, err := s.scopeFeeds(ctx, s.r, userID, feedID, folderID)
		if err != nil {
			return 0, err
		}
		scope, args = "+user_id = ? AND feed_id IN (SELECT value FROM json_each(?))", []any{userID, feeds}
	}
	query := "UPDATE articles SET is_read = 1, change_seq = ? WHERE id IN (SELECT id FROM articles WHERE " + scope +
		" AND is_read = 0 AND id <= ? LIMIT ?)"
	for {
		var n int64
		err := s.write(ctx, func(tx *sql.Tx) error {
			seq, err := nextSeq(ctx, tx)
			if err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, query, append(append([]any{seq}, args...), maxID, markBatch)...)
			if err != nil {
				return err
			}
			n, err = res.RowsAffected()
			return err
		})
		if err != nil {
			return total, err
		}
		if total += n; n < markBatch {
			return total, nil
		}
	}
}

type Changes struct {
	Articles       []Article `json:"articles"`
	DeletedFeedIDs []int64   `json:"deleted_feed_ids"`
	Cursor         string    `json:"cursor"`
	HasMore        bool      `json:"has_more"`
}

func (s *Store) Changes(ctx context.Context, userID int64, cursor string, limit int) (c Changes, err error) {
	var seq, id int64
	if cursor != "" {
		if err := parseCursor(cursor, &seq, &id); err != nil {
			return c, err
		}
	}
	tx, err := s.r.BeginTx(ctx, &sql.TxOptions{ReadOnly: true}) // one snapshot for all three reads
	if err != nil {
		return c, err
	}
	defer tx.Rollback()
	var upTo int64
	if err := tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = 'change_seq'").Scan(&upTo); err != nil {
		return c, err
	}
	type row struct {
		Article
		seq int64
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+articleCols+`, a.change_seq FROM articles a
		WHERE a.user_id = ? AND (a.change_seq, a.id) > (?, ?) ORDER BY a.change_seq, a.id LIMIT ?`, userID, seq, id, limit+1)
	list, err := collect(rows, err, func(sc scanner) (r row, err error) {
		var published int64
		err = sc.Scan(append(r.fields(&published), &r.seq)...)
		r.PublishedAt = unix(published)
		return r, err
	})
	if err != nil {
		return c, err
	}
	c.Cursor = formatCursor(upTo, math.MaxInt64)
	if len(list) > limit {
		list, c.HasMore = list[:limit], true
		upTo = list[limit-1].seq
		c.Cursor = formatCursor(upTo, list[limit-1].ID)
	}
	c.Articles = make([]Article, len(list))
	for i := range list {
		c.Articles[i] = list[i].Article
	}
	c.DeletedFeedIDs = []int64{}
	if cursor == "" {
		return c, nil
	}
	rows, err = tx.QueryContext(ctx, "SELECT feed_id FROM deleted_feeds WHERE user_id = ? AND change_seq BETWEEN ? AND ?", userID, seq, upTo)
	c.DeletedFeedIDs, err = collect(rows, err, func(sc scanner) (v int64, err error) { return v, sc.Scan(&v) })
	return c, err
}

// FetchOutcome is what one fetch learned about a feed.
type FetchOutcome struct {
	FeedID      int64
	NextFetchAt time.Time
	Error       string       // plain English; empty on success
	Result      *feed.Result // nil on error
}

const excerptRunes = 300

func contentHash(it *feed.Item) int64 {
	h := fnv.New64a()
	for _, s := range []string{it.Title, it.URL, it.Author, it.ImageURL, it.HTML} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return int64(binary.BigEndian.Uint64(h.Sum(nil)))
}

// SaveFetch records a fetch and returns how many articles are new. Articles the
// publisher edited are updated in place and keep their read and star state.
// Calls for the same feed must not overlap.
func (s *Store) SaveFetch(ctx context.Context, o FetchOutcome) (added int, err error) {
	now := time.Now()
	if o.Error != "" {
		return 0, s.write(ctx, func(tx *sql.Tx) error {
			return mustAffect(tx.ExecContext(ctx, `UPDATE feeds SET last_fetch_at = ?, next_fetch_at = ?, last_error = ?,
				error_count = error_count + 1 WHERE id = ?`, now.Unix(), o.NextFetchAt.Unix(), o.Error, o.FeedID))
		})
	}
	// Compare outside the write lock: usually nothing changed.
	type change struct {
		id   int64 // 0 = new
		item *feed.Item
		hash int64
	}
	var changes []change
	if p := o.Result.Feed; p != nil && len(p.Items) > 0 {
		known, err := s.knownArticles(ctx, o.FeedID, p.Items)
		if err != nil {
			return 0, err
		}
		for i := range p.Items {
			it := &p.Items[i]
			hash := contentHash(it)
			if k, ok := known[it.GUID]; !ok {
				changes = append(changes, change{0, it, hash})
			} else if k.hash != hash {
				changes = append(changes, change{k.id, it, hash})
			}
		}
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		added = 0
		var userID int64
		// The feed may have been deleted while it was being fetched.
		err := tx.QueryRowContext(ctx, `UPDATE feeds SET last_fetch_at = ?, next_fetch_at = ?, last_error = '', error_count = 0,
			etag = ?, last_modified = ? WHERE id = ? RETURNING user_id`,
			now.Unix(), o.NextFetchAt.Unix(), o.Result.ETag, o.Result.LastModified, o.FeedID).Scan(&userID)
		if err != nil {
			return err
		}
		if o.Result.MovedTo != "" {
			// Ignored if the user already has a feed at the new address.
			if _, err := tx.ExecContext(ctx, "UPDATE OR IGNORE feeds SET url = ? WHERE id = ?", o.Result.MovedTo, o.FeedID); err != nil {
				return err
			}
		}
		if p := o.Result.Feed; p != nil {
			if _, err := tx.ExecContext(ctx, "UPDATE feeds SET feed_title = ?, site_url = COALESCE(NULLIF(?, ''), site_url) WHERE id = ?",
				p.Title, p.SiteURL, o.FeedID); err != nil {
				return err
			}
		}
		if len(changes) == 0 {
			return nil
		}
		seq, err := nextSeq(ctx, tx)
		if err != nil {
			return err
		}
		// Feeds list newest first; insert backwards so newer articles get higher ids.
		for i := len(changes) - 1; i >= 0; i-- {
			c := changes[i]
			it, id := c.item, c.id
			excerpt := truncate(it.Text, excerptRunes)
			if id == 0 {
				published := it.Published
				if published.IsZero() || published.After(now) || published.Unix() < 0 {
					published = now
				}
				err = tx.QueryRowContext(ctx, `INSERT INTO articles (user_id, feed_id, published_at, change_seq, content_hash, guid, url, title, author, excerpt, image_url)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
					userID, o.FeedID, published.Unix(), seq, c.hash, it.GUID, it.URL, it.Title, it.Author, excerpt, it.ImageURL).Scan(&id)
				added++
			} else {
				_, err = tx.ExecContext(ctx, `UPDATE articles SET change_seq = ?, content_hash = ?, url = ?, title = ?, author = ?, excerpt = ?, image_url = ? WHERE id = ?`,
					seq, c.hash, it.URL, it.Title, it.Author, excerpt, it.ImageURL, id)
				if err == nil {
					_, err = tx.ExecContext(ctx, "DELETE FROM article_search WHERE rowid = ?", id)
				}
			}
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO article_contents (article_id, html) VALUES (?, ?)", id, it.HTML); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO article_search (rowid, title, author, body) VALUES (?, ?, ?, ?)", id, it.Title, it.Author, it.Text); err != nil {
				return err
			}
		}
		return nil
	})
	return added, err
}

type known struct{ id, hash int64 }

func (s *Store) knownArticles(ctx context.Context, feedID int64, items []feed.Item) (map[string]known, error) {
	guids := make([]string, len(items))
	for i := range items {
		guids[i] = items[i].GUID
	}
	list, err := json.Marshal(guids)
	if err != nil {
		return nil, err
	}
	rows, err := s.r.QueryContext(ctx, "SELECT guid, id, content_hash FROM articles WHERE feed_id = ? AND guid IN (SELECT value FROM json_each(?))", feedID, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]known, len(items))
	for rows.Next() {
		var guid string
		var k known
		if err := rows.Scan(&guid, &k.id, &k.hash); err != nil {
			return nil, err
		}
		out[guid] = k
	}
	return out, rows.Err()
}

func truncate(s string, runes int) string {
	n := 0
	for i := range s {
		if n == runes {
			return strings.TrimSpace(s[:i]) + "…"
		}
		n++
	}
	return s
}

// PostsSince counts a feed's stored articles published after a time, and
// returns the date of the oldest of them.
func (s *Store) PostsSince(ctx context.Context, feedID int64, since time.Time) (n int, oldest time.Time, err error) {
	var first int64
	err = s.r.QueryRowContext(ctx, "SELECT count(*), COALESCE(min(published_at), 0) FROM articles WHERE feed_id = ? AND published_at > ?",
		feedID, since.Unix()).Scan(&n, &first)
	return n, unix(first), err
}
