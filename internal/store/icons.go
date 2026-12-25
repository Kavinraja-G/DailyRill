package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
)

const (
	iconRefresh = 30 * 24 * time.Hour
	iconRetry   = 7 * 24 * time.Hour // for sites without a usable icon
)

// FeedsNeedingIcon returns working feeds whose icon was not looked up lately.
func (s *Store) FeedsNeedingIcon(ctx context.Context, now time.Time, limit int) ([]Feed, error) {
	rows, err := s.r.QueryContext(ctx, "SELECT "+feedCols+`0 FROM feeds f JOIN users u ON u.id = f.user_id
		WHERE f.last_fetch_at IS NOT NULL AND f.last_error = '' AND u.disabled = 0
		AND f.icon_checked_at <= CASE f.icon WHEN '' THEN CAST(? AS BIGINT) ELSE CAST(? AS BIGINT) END ORDER BY f.icon_checked_at, f.id LIMIT ?`,
		now.Add(-iconRetry).Unix(), now.Add(-iconRefresh).Unix(), limit)
	return collect(rows, err, scanFeed)
}

// SaveIcon records a lookup. Without an icon it keeps the one there is.
func (s *Store) SaveIcon(ctx context.Context, feedID int64, icon *feed.Icon, now time.Time) error {
	return s.write(ctx, func(tx *txn) error {
		if err := mustAffect(tx.ExecContext(ctx, "UPDATE feeds SET icon_checked_at = ? WHERE id = ?", now.Unix(), feedID)); err != nil {
			return err
		}
		if icon == nil {
			return nil
		}
		sum := sha256.Sum256(icon.Data)
		if _, err := tx.ExecContext(ctx, "UPDATE feeds SET icon = ? WHERE id = ?", hex.EncodeToString(sum[:8]), feedID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO feed_icons (feed_id, content_type, data) VALUES (?, ?, ?)
			ON CONFLICT (feed_id) DO UPDATE SET content_type = excluded.content_type, data = excluded.data`,
			feedID, icon.ContentType, icon.Data)
		return err
	})
}

// FeedIcon returns a feed's icon and its version.
func (s *Store) FeedIcon(ctx context.Context, userID, feedID int64) (icon feed.Icon, version string, err error) {
	err = s.r.QueryRowContext(ctx, `SELECT i.content_type, i.data, f.icon FROM feed_icons i JOIN feeds f ON f.id = i.feed_id
		WHERE f.id = ? AND f.user_id = ?`, feedID, userID).Scan(&icon.ContentType, &icon.Data, &version)
	return icon, version, translate(err)
}
