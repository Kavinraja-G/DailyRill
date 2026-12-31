package store

import (
	"context"
	"errors"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
	"github.com/Kavinraja-G/DailyRill/internal/opml"
)

type Folder struct {
	ID       int64  `json:"id"`
	ParentID *int64 `json:"parent_id"`
	Name     string `json:"name"`
}

type Feed struct {
	ID          int64      `json:"id"`
	UserID      int64      `json:"-"`
	FolderID    *int64     `json:"folder_id"`
	URL         string     `json:"url"`
	SiteURL     string     `json:"site_url"`
	Title       string     `json:"title"`
	CustomTitle string     `json:"custom_title"`
	Unread      int        `json:"unread"`
	LastFetchAt *time.Time `json:"last_fetch_at"`
	NextFetchAt time.Time  `json:"next_fetch_at"`
	LastError   string     `json:"last_error"`
	Icon        string     `json:"icon"`

	ETag         string `json:"-"`
	LastModified string `json:"-"`
	ErrorCount   int    `json:"-"`
}

func scanFolder(sc scanner) (f Folder, err error) {
	err = sc.Scan(&f.ID, &f.ParentID, &f.Name)
	return f, translate(err)
}

func (s *Store) Folders(ctx context.Context, userID int64) ([]Folder, error) {
	rows, err := s.r.QueryContext(ctx, "SELECT id, parent_id, name FROM folders WHERE user_id = ? ORDER BY lower(name), id", userID)
	return collect(rows, err, scanFolder)
}

func ownFolder(ctx context.Context, tx *txn, userID int64, folderID *int64) error {
	if folderID == nil {
		return nil
	}
	var one int
	return tx.QueryRowContext(ctx, "SELECT 1 FROM folders WHERE id = ? AND user_id = ?", *folderID, userID).Scan(&one)
}

func insertFolder(ctx context.Context, tx *txn, userID int64, name string, parentID *int64) (Folder, error) {
	return scanFolder(tx.QueryRowContext(ctx,
		"INSERT INTO folders (user_id, parent_id, name) VALUES (?, ?, ?) RETURNING id, parent_id, name", userID, parentID, name))
}

// folderNamed finds a folder, or makes it.
func folderNamed(ctx context.Context, tx *txn, userID int64, name string, parentID *int64) (Folder, error) {
	f, err := scanFolder(tx.QueryRowContext(ctx,
		"SELECT id, parent_id, name FROM folders WHERE user_id = ? AND parent_id IS NOT DISTINCT FROM ? AND name = ? ORDER BY id LIMIT 1", userID, parentID, name))
	if errors.Is(err, ErrNotFound) {
		return insertFolder(ctx, tx, userID, name, parentID)
	}
	return f, err
}

func (s *Store) CreateFolder(ctx context.Context, userID int64, name string, parentID *int64) (f Folder, err error) {
	err = s.write(ctx, func(tx *txn) error {
		if err := ownFolder(ctx, tx, userID, parentID); err != nil {
			return err
		}
		f, err = insertFolder(ctx, tx, userID, name, parentID)
		return err
	})
	return f, err
}

// UpdateFolder renames the folder if name is set and moves it if move is true.
func (s *Store) UpdateFolder(ctx context.Context, userID, id int64, name *string, move bool, parentID *int64) (f Folder, err error) {
	err = s.write(ctx, func(tx *txn) error {
		if err := ownFolder(ctx, tx, userID, &id); err != nil {
			return err
		}
		if move {
			if err := ownFolder(ctx, tx, userID, parentID); err != nil {
				return err
			}
			var cycle bool
			if err := tx.QueryRowContext(ctx, `WITH RECURSIVE up(id) AS (
				SELECT CAST(? AS BIGINT) UNION SELECT parent_id FROM folders JOIN up USING (id) WHERE parent_id IS NOT NULL)
				SELECT EXISTS (SELECT 1 FROM up WHERE id = ?)`, parentID, id).Scan(&cycle); err != nil {
				return err
			}
			if cycle {
				return ErrCycle
			}
			if _, err := tx.ExecContext(ctx, "UPDATE folders SET parent_id = ? WHERE id = ?", parentID, id); err != nil {
				return err
			}
		}
		f, err = scanFolder(tx.QueryRowContext(ctx, "UPDATE folders SET name = COALESCE(?, name) WHERE id = ? RETURNING id, parent_id, name", name, id))
		return err
	})
	return f, err
}

// DeleteFolder moves the folder's feeds and subfolders up one level.
func (s *Store) DeleteFolder(ctx context.Context, userID, id int64) error {
	return s.write(ctx, func(tx *txn) error {
		var parent *int64
		if err := tx.QueryRowContext(ctx, "SELECT parent_id FROM folders WHERE id = ? AND user_id = ?", id, userID).Scan(&parent); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE feeds SET folder_id = ? WHERE folder_id = ?", parent, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE folders SET parent_id = ? WHERE parent_id = ?", parent, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM folders WHERE id = ?", id)
		return err
	})
}

// The unread count is a separate column so that callers who ignore it do not pay for it.
const (
	feedTitle = "COALESCE(NULLIF(f.custom_title, ''), NULLIF(f.feed_title, ''), f.url)"
	feedCols  = `f.id, f.user_id, f.folder_id, f.url, f.site_url, ` + feedTitle + `, f.custom_title,
		f.last_fetch_at, f.next_fetch_at, f.last_error, f.icon, f.etag, f.last_modified, f.error_count, `
	unreadCol = "(SELECT count(*) FROM articles a WHERE a.feed_id = f.id AND a.is_read = 0)"
)

func scanFeed(sc scanner) (f Feed, err error) {
	var last *int64
	var next int64
	err = sc.Scan(&f.ID, &f.UserID, &f.FolderID, &f.URL, &f.SiteURL, &f.Title, &f.CustomTitle,
		&last, &next, &f.LastError, &f.Icon, &f.ETag, &f.LastModified, &f.ErrorCount, &f.Unread)
	if last != nil {
		t := unix(*last)
		f.LastFetchAt = &t
	}
	f.NextFetchAt = unix(next)
	return f, translate(err)
}

func (s *Store) Feeds(ctx context.Context, userID int64) ([]Feed, error) {
	rows, err := s.r.QueryContext(ctx, "SELECT "+feedCols+unreadCol+" FROM feeds f WHERE f.user_id = ? ORDER BY lower("+feedTitle+"), f.id", userID)
	return collect(rows, err, scanFeed)
}

func (s *Store) Feed(ctx context.Context, userID, id int64) (Feed, error) {
	return scanFeed(s.r.QueryRowContext(ctx, "SELECT "+feedCols+unreadCol+" FROM feeds f WHERE f.id = ? AND f.user_id = ?", id, userID))
}

func insertFeed(ctx context.Context, tx *txn, userID int64, url, siteURL, title string, folderID *int64, due int64) (id int64, err error) {
	err = tx.QueryRowContext(ctx, "INSERT INTO feeds (user_id, folder_id, url, site_url, custom_title, next_fetch_at) VALUES (?, ?, ?, ?, ?, ?) RETURNING id",
		userID, folderID, url, siteURL, title, due).Scan(&id)
	return id, err
}

// CreateFeed adds a feed the caller has just fetched. It is not due for a few
// minutes, so the scheduler cannot overlap with saving that first fetch.
func (s *Store) CreateFeed(ctx context.Context, userID int64, url, title string, folderID *int64) (f Feed, err error) {
	err = s.write(ctx, func(tx *txn) error {
		if err := ownFolder(ctx, tx, userID, folderID); err != nil {
			return err
		}
		id, err := insertFeed(ctx, tx, userID, url, "", title, folderID, time.Now().Add(10*time.Minute).Unix())
		if err != nil {
			return err
		}
		f, err = scanFeed(tx.QueryRowContext(ctx, "SELECT "+feedCols+"0 FROM feeds f WHERE f.id = ?", id))
		return err
	})
	return f, err
}

// UpdateFeed renames the feed if title is set and moves it if move is true.
func (s *Store) UpdateFeed(ctx context.Context, userID, id int64, title *string, move bool, folderID *int64) (Feed, error) {
	err := s.write(ctx, func(tx *txn) error {
		if move {
			if err := ownFolder(ctx, tx, userID, folderID); err != nil {
				return err
			}
		}
		return mustAffect(tx.ExecContext(ctx, `UPDATE feeds SET custom_title = COALESCE(?, custom_title),
			folder_id = CASE WHEN ? = 1 THEN ? ELSE folder_id END WHERE id = ? AND user_id = ?`, title, move, folderID, id, userID))
	})
	if err != nil {
		return Feed{}, err
	}
	return s.Feed(ctx, userID, id)
}

func (s *Store) DeleteFeed(ctx context.Context, userID, id int64) error {
	return s.write(ctx, func(tx *txn) error {
		if err := mustAffect(tx.ExecContext(ctx, "DELETE FROM feeds WHERE id = ? AND user_id = ?", id, userID)); err != nil {
			return err
		}
		seq, err := nextSeq(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO deleted_feeds (user_id, change_seq, feed_id) VALUES (?, ?, ?)", userID, seq, id)
		return err
	})
}

// refreshPause protects websites from someone pressing refresh again and again.
const refreshPause = time.Minute

// QueueFeeds makes one feed (or all, when id is 0) due now, except those that
// were fetched moments ago.
func (s *Store) QueueFeeds(ctx context.Context, userID, id int64) error {
	return s.write(ctx, func(tx *txn) error {
		if id != 0 {
			var one int
			if err := tx.QueryRowContext(ctx, "SELECT 1 FROM feeds WHERE id = ? AND user_id = ?", id, userID).Scan(&one); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE feeds SET next_fetch_at = 0 WHERE user_id = ? AND CAST(? AS BIGINT) IN (0, id)
			AND COALESCE(last_fetch_at, 0) <= ?`, userID, id, time.Now().Add(-refreshPause).Unix())
		return err
	})
}

// DueFeeds returns all feeds whose fetch time has come, most overdue first. A
// limit would let many feeds of one slow website hide those of all others.
func (s *Store) DueFeeds(ctx context.Context, now time.Time) ([]Feed, error) {
	rows, err := s.r.QueryContext(ctx, "SELECT "+feedCols+`0 FROM feeds f JOIN users u ON u.id = f.user_id
		WHERE f.next_fetch_at <= ? AND u.disabled = 0 ORDER BY f.next_fetch_at`, now.Unix())
	return collect(rows, err, scanFeed)
}

// ImportOutlines adds folders and feeds in one transaction, reusing folders
// with the same name. It skips feeds the user already has and addresses that
// cannot be a feed.
func (s *Store) ImportOutlines(ctx context.Context, userID int64, outlines []opml.Outline) (added, skipped int, err error) {
	err = s.write(ctx, func(tx *txn) error {
		added, skipped = 0, 0
		var walk func([]opml.Outline, *int64) error
		walk = func(list []opml.Outline, parent *int64) error {
			for _, o := range list {
				if o.FeedURL != "" {
					address, err := feed.CleanURL(o.FeedURL)
					if err != nil {
						skipped++
						continue
					}
					var exists bool
					if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM feeds WHERE user_id = ? AND url = ?)", userID, address).Scan(&exists); err != nil {
						return err
					}
					if exists {
						skipped++
						continue
					}
					if _, err := insertFeed(ctx, tx, userID, address, feed.CleanLink(o.SiteURL), o.Title, parent, 0); err != nil {
						return err
					}
					added++
					continue
				}
				if o.Title == "" {
					o.Title = "Untitled"
				}
				folder, err := folderNamed(ctx, tx, userID, o.Title, parent)
				if err != nil {
					return err
				}
				if err := walk(o.Children, &folder.ID); err != nil {
					return err
				}
			}
			return nil
		}
		return walk(outlines, nil)
	})
	return added, skipped, err
}
