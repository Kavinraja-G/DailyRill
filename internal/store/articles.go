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
	"strconv"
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

var (
	ErrBadCursor = errors.New("the cursor is not valid")
	// ErrOldCursor means that a client was away too long to be told what is gone.
	ErrOldCursor = errors.New("the cursor is too old")
)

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
		ids, err := s.scopeFeeds(ctx, userID, q.FeedID, q.FolderID)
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
		if s.r.pg {
			list, err := s.searchPostgres(ctx, userID, q, filter, feeds, curB)
			if err != nil {
				return nil, "", err
			}
			return onePage(list, q.Limit)
		}
		// Ordered by id (arrival), which the search index can stream. Ordering by
		// date would mean loading every match of a common word first.
		query, args = "SELECT "+articleCols+` FROM article_search JOIN articles a ON a.id = article_search.rowid
			WHERE article_search MATCH ? AND a.user_id = ?`+filter, []any{search, userID}
		if feeds != "" {
			query += " AND a.feed_id IN (" + s.r.idList() + ")"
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
		if s.r.pg {
			query = "SELECT " + articleCols + " FROM (" + s.r.idList() + ") f(id) CROSS JOIN LATERAL (SELECT * FROM articles a WHERE a.feed_id = f.id" +
				filter + page + order + ") a" + order
			args = append([]any{feeds}, pageArgs...)
			break
		}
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
	return onePage(list, q.Limit)
}

// onePage cuts off the extra article that shows there is a next page.
func onePage(list []Article, limit int) ([]Article, string, error) {
	if len(list) <= limit {
		return list, "", nil
	}
	last := list[limit-1]
	return list[:limit], formatCursor(last.PublishedAt.Unix(), last.ID), nil
}

// MaxArticleID returns the newest article id. Later articles always get higher ones. Read it before
// listing articles, so that marking up to it never covers one not yet shown.
func (s *Store) MaxArticleID(ctx context.Context) (id int64, err error) {
	err = s.r.QueryRowContext(ctx, "SELECT COALESCE(max(id), 0) FROM articles").Scan(&id)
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

// scopeFeeds returns the user's feed ids in a feed or folder tree as JSON.
func (s *Store) scopeFeeds(ctx context.Context, userID, feedID, folderID int64) (string, error) {
	table, id := "feeds", feedID
	query, args := "SELECT id FROM feeds WHERE id = ?", []any{feedID}
	if feedID == 0 {
		table, id = "folders", folderID
		query, args = `WITH RECURSIVE tree(id) AS (
				SELECT id FROM folders WHERE id = ?
				UNION SELECT c.id FROM folders c JOIN tree ON c.parent_id = tree.id)
			SELECT id FROM feeds WHERE folder_id IN (SELECT id FROM tree)`, []any{folderID}
	}
	var one int
	if err := s.r.QueryRowContext(ctx, "SELECT 1 FROM "+table+" WHERE id = ? AND user_id = ?", id, userID).Scan(&one); err != nil {
		return "", translate(err)
	}
	rows, err := s.r.QueryContext(ctx, query, args...)
	ids, err := collect(rows, err, func(sc scanner) (v int64, err error) { return v, sc.Scan(&v) })
	if err != nil {
		return "", err
	}
	list, err := json.Marshal(ids)
	return string(list), err
}

func (s *Store) Article(ctx context.Context, userID, id int64) (d ArticleDetail, err error) {
	var published int64
	err = s.r.QueryRowContext(ctx, "SELECT "+articleCols+`, c.html FROM articles a JOIN article_contents c ON c.article_id = a.id
		WHERE a.id = ? AND a.user_id = ?`, id, userID).Scan(append(d.fields(&published), &d.Content)...)
	d.PublishedAt = unix(published)
	return d, translate(err)
}

func (s *Store) UpdateArticle(ctx context.Context, userID, id int64, read, starred *bool) error {
	return s.write(ctx, func(tx *txn) error {
		seq, err := nextSeq(ctx, tx)
		if err != nil {
			return err
		}
		// Removing a star also counts as reading it now, or an old article would
		// be cleaned up at once.
		return mustAffect(tx.ExecContext(ctx, `UPDATE articles SET is_read = COALESCE(?, is_read), is_starred = COALESCE(?, is_starred),
			read_at = CASE WHEN COALESCE(?, is_read) = is_read AND COALESCE(?, is_starred) = is_starred THEN read_at
				WHEN COALESCE(?, is_read) = 1 THEN CAST(? AS BIGINT) ELSE 0 END,
			change_seq = ? WHERE id = ? AND user_id = ?`, read, starred, read, starred, read, time.Now().Unix(), seq, id, userID))
	})
}

// markBatch keeps each write short, so that others get their turn in between.
const markBatch = 5000

// MarkRead marks unread articles up to maxID read, in one feed, one folder tree
// or everywhere. If it is interrupted, what it has marked so far stays marked.
// UndoMarkRead takes the changes it returns.
func (s *Store) MarkRead(ctx context.Context, userID, feedID, folderID, maxID int64) (total int64, changes []int64, err error) {
	changes = []int64{}
	// The user's index covers everything; a few feeds are found faster through
	// theirs, and "+" keeps SQLite from choosing the former for the latter.
	scope, args := "user_id = ?", []any{userID}
	if feedID != 0 || folderID != 0 {
		feeds, err := s.scopeFeeds(ctx, userID, feedID, folderID)
		if err != nil {
			return 0, nil, err
		}
		scope, args = "+user_id = ? AND feed_id IN ("+s.r.idList()+")", []any{userID, feeds}
	}
	query := "UPDATE articles SET is_read = 1, read_at = ?, change_seq = ? WHERE id IN (SELECT id FROM articles WHERE " + scope +
		" AND is_read = 0 AND id <= ? LIMIT ?)"
	for {
		var n, seq int64
		err := s.write(ctx, func(tx *txn) (err error) {
			if seq, err = nextSeq(ctx, tx); err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, query, append(append([]any{time.Now().Unix(), seq}, args...), maxID, markBatch)...)
			if err != nil {
				return err
			}
			n, err = res.RowsAffected()
			return err
		})
		if err != nil {
			return total, changes, err
		}
		if n > 0 {
			changes = append(changes, seq)
		}
		if total += n; n < markBatch {
			return total, changes, nil
		}
	}
}

// UndoMarkRead makes the articles unread again that were marked with these
// changes, except those that changed once more since.
func (s *Store) UndoMarkRead(ctx context.Context, userID int64, changes []int64) error {
	for _, change := range changes {
		if err := s.write(ctx, func(tx *txn) error {
			seq, err := nextSeq(ctx, tx)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "UPDATE articles SET is_read = 0, read_at = 0, change_seq = ? WHERE user_id = ? AND change_seq = ? AND is_read = 1", seq, userID, change)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

type Changes struct {
	Articles          []Article `json:"articles"`
	RemovedArticleIDs []int64   `json:"removed_article_ids"`
	DeletedFeedIDs    []int64   `json:"deleted_feed_ids"`
	Cursor            string    `json:"cursor"`
	HasMore           bool      `json:"has_more"`
}

func (s *Store) Changes(ctx context.Context, userID int64, cursor string, limit int) (c Changes, err error) {
	var seq, id int64
	now := time.Now()
	if cursor != "" {
		// The last part is when it was handed out.
		i := max(strings.LastIndexByte(cursor, '.'), 0)
		if err := parseCursor(cursor[:i], &seq, &id); err != nil {
			return c, err
		}
		at, err := strconv.ParseInt(cursor[i+1:], 10, 64)
		if err != nil {
			return c, ErrBadCursor
		}
		if at < now.Add(-maxCursorAge).Unix() {
			return c, ErrOldCursor
		}
	}
	defer func() { c.Cursor = fmt.Sprintf("%s.%d", c.Cursor, now.Unix()) }()
	opts := &sql.TxOptions{ReadOnly: true} // one snapshot for all reads
	if s.r.pg {
		opts.Isolation = sql.LevelRepeatableRead // SQLite always works this way
	}
	begun, err := s.r.BeginTx(ctx, opts)
	if err != nil {
		return c, err
	}
	defer begun.Rollback()
	tx := &txn{begun, s.r.pg}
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
	c.RemovedArticleIDs, c.DeletedFeedIDs = []int64{}, []int64{}
	if cursor == "" {
		return c, nil
	}
	gone := func(what string) ([]int64, error) {
		rows, err := tx.QueryContext(ctx, "SELECT "+what+" WHERE user_id = ? AND change_seq BETWEEN ? AND ?", userID, seq, upTo)
		return collect(rows, err, func(sc scanner) (v int64, err error) { return v, sc.Scan(&v) })
	}
	if c.RemovedArticleIDs, err = gone("article_id FROM removed_articles"); err != nil {
		return c, err
	}
	c.DeletedFeedIDs, err = gone("feed_id FROM deleted_feeds")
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
		return 0, s.write(ctx, func(tx *txn) error {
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
	var seenAgain []string // removed articles that the feed still lists
	if p := o.Result.Feed; p != nil && len(p.Items) > 0 {
		known, err := s.knownArticles(ctx, o.FeedID, p.Items)
		if err != nil {
			return 0, err
		}
		for i := range p.Items {
			it := &p.Items[i]
			hash := contentHash(it)
			if k, ok := known[CleanText(it.GUID)]; !ok {
				changes = append(changes, change{0, it, hash})
			} else if k.id == 0 {
				if k.seenAt < now.Add(-24*time.Hour).Unix() { // once a day is enough
					seenAgain = append(seenAgain, CleanText(it.GUID))
				}
			} else if k.hash != hash {
				changes = append(changes, change{k.id, it, hash})
			}
		}
	}
	err = s.write(ctx, func(tx *txn) error {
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
			if _, err := tx.ExecContext(ctx, `UPDATE feeds SET url = ? WHERE id = ?
				AND NOT EXISTS (SELECT 1 FROM feeds x WHERE x.user_id = ? AND x.url = ?)`, o.Result.MovedTo, o.FeedID, userID, o.Result.MovedTo); err != nil {
				return err
			}
		}
		if p := o.Result.Feed; p != nil {
			if _, err := tx.ExecContext(ctx, "UPDATE feeds SET feed_title = ?, site_url = COALESCE(NULLIF(?, ''), site_url) WHERE id = ?",
				p.Title, p.SiteURL, o.FeedID); err != nil {
				return err
			}
		}
		if p := o.Result.Feed; p != nil && len(p.Items) > 0 {
			if err := s.forgetRemoved(ctx, tx, o.FeedID, seenAgain, now); err != nil {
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
				err = mustAffect(tx.ExecContext(ctx, `UPDATE articles SET change_seq = ?, content_hash = ?, url = ?, title = ?, author = ?, excerpt = ?, image_url = ? WHERE id = ?`,
					seq, c.hash, it.URL, it.Title, it.Author, excerpt, it.ImageURL, id))
				if errors.Is(err, ErrNotFound) {
					continue // removed since we looked
				}
			}
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO article_contents (article_id, html) VALUES (?, ?)
				ON CONFLICT (article_id) DO UPDATE SET html = excluded.html`, id, it.HTML); err != nil {
				return err
			}
			if err := indexArticle(ctx, tx, id, c.id != 0, it); err != nil {
				return err
			}
		}
		return nil
	})
	return added, err
}

// known is an article that we have, or had: then id is 0.
type known struct{ id, hash, seenAt int64 }

// forgetRemoved notes which removed articles a feed still lists, and forgets
// those it has not listed for long.
func (s *Store) forgetRemoved(ctx context.Context, tx *txn, feedID int64, listed []string, now time.Time) error {
	if len(listed) > 0 {
		same, args, err := s.sameGUID(listed)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE removed_articles SET seen_at = ? WHERE feed_id = ? AND "+same, append([]any{now.Unix(), feedID}, args...)...); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM removed_articles WHERE feed_id = ? AND seen_at < ?", feedID, now.Add(-keepRemoved).Unix())
	return err
}

// sameGUID is a condition for rows with one of the guids.
func (s *Store) sameGUID(guids []string) (condition string, args []any, err error) {
	list, err := json.Marshal(guids)
	if err != nil {
		return "", nil, err
	}
	condition, args = "guid IN ("+s.r.textList()+")", []any{string(list)}
	if s.r.pg { // its index
		condition, args = condition+" AND md5(guid) IN (SELECT md5(value) FROM json_array_elements_text(CAST(? AS JSON)))", append(args, string(list))
	}
	return condition, args, nil
}

func (s *Store) knownArticles(ctx context.Context, feedID int64, items []feed.Item) (map[string]known, error) {
	guids := make([]string, len(items))
	for i := range items {
		guids[i] = CleanText(items[i].GUID)
	}
	same, args, err := s.sameGUID(guids)
	if err != nil {
		return nil, err
	}
	args = append([]any{feedID}, args...)
	rows, err := s.r.QueryContext(ctx, "SELECT guid, id, content_hash, 0 FROM articles WHERE feed_id = ? AND "+same+
		" UNION ALL SELECT guid, 0, 0, seen_at FROM removed_articles WHERE feed_id = ? AND "+same, append(args, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]known, len(items))
	for rows.Next() {
		var guid string
		var k known
		if err := rows.Scan(&guid, &k.id, &k.hash, &k.seenAt); err != nil {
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
