package main

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// checkEmpty protects a database that is in use: the benchmark fills it.
func checkEmpty() error {
	db, err := sql.Open("pgx", *postgres)
	if err != nil {
		return err
	}
	defer db.Close()
	var tables int
	if err := db.QueryRow("SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema()").Scan(&tables); err != nil {
		return err
	}
	if tables > 0 {
		return fmt.Errorf("the Postgres database already has %d tables; the benchmark needs an empty one", tables)
	}
	return nil
}

// seedPostgres adds the same kind of articles as seed, in bulk.
func seedPostgres(db *sql.DB, userID, seq int64, feedIDs []int64, add int) error {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	exec := func(query string) error {
		_, err := conn.ExecContext(ctx, query)
		return err
	}
	if err := exec("CREATE TEMP TABLE seed (n BIGINT, feed_id BIGINT, published_at BIGINT, content_hash BIGINT, title TEXT, body TEXT, html TEXT)"); err != nil {
		return err
	}
	r := rand.New(rand.NewPCG(1, 2))
	next := articleMaker(r, feedIDs, add)
	for done := 0; done < add; {
		batch := min(50_000, add-done)
		err := conn.Raw(func(driver any) error {
			c := driver.(*stdlib.Conn).Conn()
			_, err := c.CopyFrom(ctx, pgx.Identifier{"seed"}, []string{"n", "feed_id", "published_at", "content_hash", "title", "body", "html"},
				pgx.CopyFromSlice(batch, func(i int) ([]any, error) {
					a := next(done + i)
					return []any{done + i, a.feedID, a.published, a.hash, a.title, a.text, a.html}, nil
				}))
			return err
		})
		if err != nil {
			return err
		}
		for _, q := range []string{
			fmt.Sprintf(`INSERT INTO articles (user_id, feed_id, published_at, is_read, change_seq, content_hash, guid, url, title, author, excerpt, image_url)
				SELECT %d, feed_id, published_at, CASE WHEN content_hash %% 5 = 0 THEN 0 ELSE 1 END, %d, content_hash, 'seed-' || n,
				'https://example.com/seed/' || n, title, 'Ada Writer', left(body, 300) || '…', '' FROM seed ORDER BY n`, userID, seq+1),
			"INSERT INTO article_contents SELECT a.id, s.html FROM seed s JOIN articles a ON a.feed_id = s.feed_id AND md5(a.guid) = md5('seed-' || s.n)",
			`INSERT INTO article_search SELECT a.id, to_tsvector('simple', s.title || ' Ada Writer ' || s.body)
				FROM seed s JOIN articles a ON a.feed_id = s.feed_id AND md5(a.guid) = md5('seed-' || s.n)`,
			"TRUNCATE seed",
		} {
			if err := exec(q); err != nil {
				return err
			}
		}
		if done += batch; done%100_000 == 0 {
			progress("seeded %d", done)
		}
	}
	progress("tidying the tables")
	for _, q := range []string{
		fmt.Sprintf("UPDATE meta SET value = %d WHERE key = 'change_seq'", seq+1),
		"UPDATE articles SET is_read = CASE WHEN content_hash % 5 = 0 THEN 0 ELSE 1 END WHERE guid NOT LIKE 'seed-%'",
		"VACUUM ANALYZE",
	} {
		if err := exec(q); err != nil {
			return err
		}
	}
	return nil
}

type madeArticle struct {
	feedID, published, hash int64
	title, text, html       string
}

// articleMaker returns a function that makes the article with a given number.
func articleMaker(r *rand.Rand, feedIDs []int64, add int) func(n int) madeArticle {
	bodies := make([]string, 4000)
	for i := range bodies {
		bodies[i] = body(r)
	}
	now := time.Now()
	step := 365 * 24 * time.Hour / time.Duration(max(add, 1))
	return func(n int) madeArticle {
		html := bodies[r.IntN(len(bodies))]
		// Links are left out of the searchable text, roughly as parsing would.
		text := tags.Replace(html)
		title := sentence(r, 8)
		if r.IntN(2) == 0 {
			text += " " + commonWord
		}
		if n%rareEvery == 7 {
			text += " " + rareWord
		}
		return madeArticle{feedIDs[n%len(feedIDs)], now.Add(-time.Duration(add-n) * step).Unix(), r.Int64(), title, text, html}
	}
}
