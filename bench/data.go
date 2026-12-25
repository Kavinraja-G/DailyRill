package main

import (
	"database/sql"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	commonWord = "update" // in about half of all articles
	rareWord   = "quokka" // in one article of rareEvery
	rareEvery  = 10_000
)

var vocabulary = func() (words []string) {
	syllables := strings.Fields("ka lo mi ren ta vu sel dor an pi mon gra tes lu ber shi fo na qui ze")
	for _, a := range syllables {
		for _, b := range syllables {
			for _, c := range syllables[:10] {
				words = append(words, a+b+c)
			}
		}
	}
	return words
}()

var tags = strings.NewReplacer("<p>", "", "</p>", " ", `<a href="https://example.com/`, "", "</a>", "")

func hash(s string) (h uint64) {
	for _, c := range []byte(s) {
		h = h*31 + uint64(c)
	}
	return h
}

// sentence picks words with a skew, so some are far more frequent than others.
func sentence(r *rand.Rand, n int) string {
	words := make([]string, n)
	for i := range words {
		x := r.Float64()
		words[i] = vocabulary[int(x*x*x*float64(len(vocabulary)))]
	}
	return strings.Join(words, " ")
}

// body is about 2 KB of HTML.
func body(r *rand.Rand) string {
	var b strings.Builder
	for b.Len() < 1900 {
		fmt.Fprintf(&b, `<p>%s <a href="https://example.com/%d">%s</a> %s.</p>`, sentence(r, 20), r.IntN(1000), sentence(r, 2), sentence(r, 15))
	}
	return b.String()
}

func open(dir string) (*sql.DB, error) {
	if *postgres != "" {
		return sql.Open("pgx", *postgres)
	}
	q := url.Values{"_pragma": {"busy_timeout(60000)", "journal_mode(WAL)", "synchronous(OFF)"}}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", OmitHost: true,
		Path: filepath.ToSlash(filepath.Join(dir, "dailyrill.db")), RawQuery: q.Encode()}).String())
	if err == nil {
		db.SetMaxOpenConns(1)
	}
	return db, err
}

// waitFetched watches the database, so that waiting costs the server nothing.
func waitFetched(dir string, want int) (ok, failed int, err error) {
	db, err := open(dir)
	if err != nil {
		return 0, 0, err
	}
	defer db.Close()
	for deadline := time.Now().Add(10 * time.Minute); ; time.Sleep(100 * time.Millisecond) {
		var done int
		err := db.QueryRow("SELECT count(last_fetch_at), count(NULLIF(last_error, '')) FROM feeds").Scan(&done, &failed)
		if err != nil {
			return 0, 0, err
		}
		if done >= want {
			if failed > 0 {
				var msg string
				db.QueryRow("SELECT last_error FROM feeds WHERE last_error != '' LIMIT 1").Scan(&msg)
				progress("%d feeds failed, for example: %s", failed, msg)
			}
			return done - failed, failed, nil
		}
		if time.Now().After(deadline) {
			return 0, 0, fmt.Errorf("only %d of %d feeds were fetched in 10 minutes", done, want)
		}
	}
}

// seed adds articles until there are want, spread over all feeds and the past year.
// A fifth is unread: those whose content_hash divides by 5.
func seed(dir string, want int) (total, unread int, err error) {
	db, err := open(dir)
	if err != nil {
		return 0, 0, err
	}
	defer db.Close()

	var have int
	var userID, seq int64
	if err := db.QueryRow("SELECT (SELECT count(*) FROM articles), (SELECT id FROM users), (SELECT value FROM meta WHERE key = 'change_seq')").Scan(&have, &userID, &seq); err != nil {
		return 0, 0, err
	}
	var feedIDs []int64
	rows, err := db.Query("SELECT id FROM feeds ORDER BY id")
	if err != nil {
		return 0, 0, err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, 0, err
		}
		feedIDs = append(feedIDs, id)
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}

	add := max(want-have, 0)
	if *postgres != "" {
		if err := seedPostgres(db, userID, seq, feedIDs, add); err != nil {
			return 0, 0, err
		}
		err = db.QueryRow(totals).Scan(&total, &unread)
		return total, unread, err
	}
	next := articleMaker(rand.New(rand.NewPCG(1, 2)), feedIDs, add)
	for done := 0; done < add; {
		tx, err := db.Begin()
		if err != nil {
			return 0, 0, err
		}
		insert := func(query string) *sql.Stmt {
			s, e := tx.Prepare(query)
			if e != nil {
				err = e
			}
			return s
		}
		article := insert(`INSERT INTO articles (user_id, feed_id, published_at, is_read, change_seq, content_hash, guid, url, title, author, excerpt, image_url)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '') RETURNING id`)
		content := insert("INSERT INTO article_contents (article_id, html) VALUES (?, ?)")
		search := insert("INSERT INTO article_search (rowid, title, author, body) VALUES (?, ?, ?, ?)")
		if err != nil {
			tx.Rollback()
			return 0, 0, err
		}
		for batch := 0; batch < 10_000 && done < add; batch, done = batch+1, done+1 {
			a := next(done)
			var id int64
			err := article.QueryRow(userID, a.feedID, a.published, a.hash%5 != 0, seq+1, a.hash, fmt.Sprintf("seed-%d", done),
				fmt.Sprintf("https://example.com/seed/%d", done), a.title, "Ada Writer", a.text[:300]+"…").Scan(&id)
			if err == nil {
				_, err = content.Exec(id, a.html)
			}
			if err == nil {
				_, err = search.Exec(id, a.title, "Ada Writer", a.text)
			}
			if err != nil {
				tx.Rollback()
				return 0, 0, err
			}
		}
		if err := tx.Commit(); err != nil {
			return 0, 0, err
		}
		if done%100_000 == 0 {
			progress("seeded %d", done)
		}
	}
	if _, err := db.Exec("UPDATE meta SET value = ? WHERE key = 'change_seq'", seq+1); err != nil {
		return 0, 0, err
	}
	// Articles from the first fetch get the same share of unread ones.
	if _, err := db.Exec("UPDATE articles SET is_read = content_hash % 5 != 0 WHERE guid NOT LIKE 'seed-%'"); err != nil {
		return 0, 0, err
	}
	if err := tidy(db); err != nil {
		return 0, 0, err
	}
	err = db.QueryRow(totals).Scan(&total, &unread)
	return total, unread, err
}

const totals = "SELECT count(*), count(*) FILTER (WHERE is_read = 0) FROM articles"

// tidy finishes what the database would otherwise do in the background later.
func tidy(db *sql.DB) error {
	query := "PRAGMA wal_checkpoint(TRUNCATE)"
	if *postgres != "" {
		query = "VACUUM ANALYZE articles"
	}
	_, err := db.Exec(query)
	return err
}

// suppressBackup stops the server's daily backup, which would otherwise start a
// minute after the restart and disturb the measurements.
func suppressBackup(dir string) error {
	backups := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backups, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(backups, "bench-placeholder.db"), nil, 0o600)
}
