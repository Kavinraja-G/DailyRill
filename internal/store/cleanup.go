package store

import (
	"context"
	"encoding/json"
	"time"
)

const (
	// removeBatch keeps each write short, so that others get their turn in between.
	removeBatch = 1000
	// keepRemoved is how long a removed article is remembered after its feed last
	// listed it. A feed may leave an entry out for a while and bring it back.
	keepRemoved = 90 * 24 * time.Hour
	// maxCursorAge is how long a syncing client may stay away. It is shorter than
	// keepRemoved, so that a client hears of every removal or has to start over.
	maxCursorAge = 60 * 24 * time.Hour
)

// RemoveOldArticles removes read articles of the users who asked for that, once
// the time they chose has passed since reading. It never touches unread or
// starred ones.
func (s *Store) RemoveOldArticles(ctx context.Context, now time.Time) (total int64, err error) {
	type user struct {
		id       int64
		settings string
	}
	rows, err := s.r.QueryContext(ctx, "SELECT id, settings FROM users ORDER BY id")
	users, err := collect(rows, err, func(sc scanner) (u user, err error) { return u, sc.Scan(&u.id, &u.settings) })
	if err != nil {
		return 0, err
	}
	for _, u := range users {
		set, err := parseSettings(u.settings)
		if err != nil {
			return total, err
		}
		if set.RemoveAfterMonths == 0 {
			continue
		}
		readBefore := now.AddDate(0, -set.RemoveAfterMonths, 0)
		for {
			n, err := s.removeBatch(ctx, u.id, readBefore, now)
			total += n
			if err != nil {
				return total, err
			}
			if n < removeBatch {
				break
			}
		}
	}
	return total, nil
}

func (s *Store) removeBatch(ctx context.Context, userID int64, readBefore, now time.Time) (n int64, err error) {
	err = s.write(ctx, func(tx *txn) error {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM articles WHERE user_id = ? AND is_read = 1 AND is_starred = 0
			AND read_at < ? ORDER BY read_at LIMIT ?`, userID, readBefore.Unix(), removeBatch)
		ids, err := collect(rows, err, func(sc scanner) (v int64, err error) { return v, sc.Scan(&v) })
		if err != nil || len(ids) == 0 {
			return err
		}
		list, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		seq, err := nextSeq(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO removed_articles (feed_id, guid, user_id, article_id, change_seq, seen_at)
			SELECT feed_id, guid, user_id, id, CAST(? AS BIGINT), CAST(? AS BIGINT) FROM articles WHERE id IN (`+s.w.idList()+`)
			ON CONFLICT DO NOTHING`, seq, now.Unix(), string(list)); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM articles WHERE id IN ("+s.w.idList()+")", string(list))
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	return n, err
}
