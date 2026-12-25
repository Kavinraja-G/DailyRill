package store

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
	"golang.org/x/text/unicode/norm"
)

const (
	maxWordBytes  = 100
	maxIndexBytes = 500_000 // Postgres refuses more than 1 MB for one article
)

// searchWords splits text at everything that is not a letter or digit, and
// removes case and accents. Doing it here, for the index as well as for what
// people type, gives both databases the same rules.
func searchWords(text string) []string {
	var words []string
	var b strings.Builder
	end := func() {
		if b.Len() > 0 {
			words = append(words, b.String())
			b.Reset()
		}
	}
	accented := false // the last letter is of a script whose marks are accents
	for _, r := range norm.NFD.String(text) {
		switch {
		case unicode.IsLetter(r), unicode.IsNumber(r):
			accented = unicode.In(r, unicode.Latin, unicode.Greek, unicode.Cyrillic)
			r = unicode.ToLower(r)
		case unicode.IsMark(r) && b.Len() > 0:
			if accented {
				continue
			}
		default:
			end()
			continue
		}
		if b.Len() < maxWordBytes {
			b.WriteRune(r)
		}
	}
	end()
	return words
}

// searchVector returns an article's words with their positions, in the form
// Postgres reads as a tsvector. The words hold only letters, digits and marks,
// so nothing in them needs escaping.
func searchVector(texts ...string) string {
	const maxPosition = 16383 // the most Postgres keeps
	positions := map[string][]int{}
	var order []string
	at, size := 0, 0
	for _, text := range texts {
		at++ // so that no phrase reaches from the title into the text
		for _, w := range searchWords(text) {
			at++
			if positions[w] == nil {
				if size += len(w) + 8; size > maxIndexBytes {
					break
				}
				order = append(order, w)
			}
			if p := positions[w]; p == nil || (at <= maxPosition && len(p) < 100) {
				positions[w] = append(p, min(at, maxPosition))
			}
		}
	}
	var b strings.Builder
	for _, w := range order {
		b.WriteString("'" + w + "':")
		for i, p := range positions[w] {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(strconv.Itoa(p))
		}
		b.WriteByte(' ')
	}
	return b.String()
}

// searchPhrases returns the words of a search. What is typed without a space,
// such as "node.js", stays together, because it must also appear side by side.
func searchPhrases(search string) (phrases [][]string) {
	for _, typed := range strings.Fields(strings.ReplaceAll(search, "\x00", " ")) {
		if words := searchWords(typed); len(words) > 0 {
			phrases = append(phrases, words)
		}
	}
	return phrases
}

// Both queries ask for all phrases, the very last word as a prefix, which suits
// search-as-you-type. The words hold only letters, digits and marks, so nothing
// people type can be search syntax. They are empty if nothing can be searched.

func ftsQuery(search string) string { return joinPhrases(search, `"`, " ", `" "`, `"*`) }

func tsQuery(search string) string { return joinPhrases(search, "('", "' <-> '", "') & ('", "':*)") }

func joinPhrases(search, open, nextWord, nextPhrase, end string) string {
	var parts []string
	for _, words := range searchPhrases(search) {
		parts = append(parts, strings.Join(words, nextWord))
	}
	if len(parts) == 0 {
		return ""
	}
	return open + strings.Join(parts, nextPhrase) + end
}

// recentWindow is how many articles are looked through without the word index.
const recentWindow = 5000

// searchPostgres returns up to one article more than fits a page, by arrival.
//
// Postgres cannot tell a common word from a rare one well enough to choose the
// fast way itself, and the wrong one takes seconds. Common words fill the page
// from the most recent articles. If they do not, there are few enough matches
// to fetch them all from the word index.
func (s *Store) searchPostgres(ctx context.Context, userID int64, q ArticleQuery, filter, feeds string, cursor int64) ([]Article, error) {
	cmp, dir := "<", "DESC"
	if q.Oldest {
		cmp, dir = ">", "ASC"
	}
	from, fromArgs := "", []any{}
	if q.Cursor != "" {
		from, fromArgs = " AND article_id "+cmp+" ?", []any{cursor}
	}
	scope, scopeArgs := " AND a.user_id = ?"+filter, []any{userID}
	if feeds != "" {
		scope, scopeArgs = scope+" AND a.feed_id IN ("+s.r.idList()+")", append(scopeArgs, feeds)
	}
	page := scope + fmt.Sprintf(" ORDER BY x.article_id %s LIMIT %d", dir, q.Limit+1)
	run := func(query string, args ...[]any) ([]Article, error) {
		rows, err := s.r.QueryContext(ctx, query, slices.Concat(args...)...)
		return collect(rows, err, scanArticle)
	}
	words := []any{tsQuery(q.Search)}

	list, err := run("SELECT "+articleCols+" FROM (SELECT article_id, words FROM article_search WHERE true"+from+
		fmt.Sprintf(" ORDER BY article_id %s LIMIT %d", dir, recentWindow)+
		") x JOIN articles a ON a.id = x.article_id WHERE x.words @@ CAST(? AS TSQUERY)"+page, fromArgs, words, scopeArgs)
	if err != nil || len(list) > q.Limit {
		return list, err
	}
	return run("WITH x AS MATERIALIZED (SELECT article_id FROM article_search WHERE words @@ CAST(? AS TSQUERY)"+from+
		") SELECT "+articleCols+" FROM x JOIN articles a ON a.id = x.article_id WHERE true"+page, words, fromArgs, scopeArgs)
}

// indexWords returns what the search index holds of an article: one value for
// Postgres, and title, author and text for SQLite.
func indexWords(it *feed.Item, pg bool) []string {
	texts := []string{CleanText(it.Title), CleanText(it.Author), CleanText(it.Text)}
	if pg {
		return []string{searchVector(texts...)}
	}
	for i := range texts {
		texts[i] = strings.Join(searchWords(texts[i]), " ")
	}
	return texts
}

// indexBatch adds many new articles, given as JSON with id and words.
func indexBatch(ctx context.Context, tx *txn, list string) error {
	query := `INSERT INTO article_search (rowid, title, author, body)
		SELECT v.value->>'id', v.value->>'$.words[0]', v.value->>'$.words[1]', v.value->>'$.words[2]' FROM `
	if tx.pg {
		query = "INSERT INTO article_search (article_id, words) SELECT CAST(v.value->>'id' AS BIGINT), CAST(v.value->'words'->>0 AS TSVECTOR) FROM "
	}
	_, err := tx.ExecContext(ctx, query+tx.jsonRows(), list)
	return err
}

func indexArticle(ctx context.Context, tx *txn, id int64, replace bool, it *feed.Item) error {
	words := indexWords(it, tx.pg)
	if tx.pg {
		_, err := tx.ExecContext(ctx, `INSERT INTO article_search (article_id, words) VALUES (?, CAST(? AS TSVECTOR))
			ON CONFLICT (article_id) DO UPDATE SET words = excluded.words`, id, words[0])
		return err
	}
	if replace {
		if _, err := tx.ExecContext(ctx, "DELETE FROM article_search WHERE rowid = ?", id); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO article_search (rowid, title, author, body) VALUES (?, ?, ?, ?)", id, words[0], words[1], words[2])
	return err
}
