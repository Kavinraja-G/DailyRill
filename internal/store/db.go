package store

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
)

// Queries are written once, with "?" for values, and run on both databases.
// These two types adapt them. Where the databases truly differ, the code asks
// whether pg is set; that happens only for search, one list and maintenance.
type (
	database struct {
		*sql.DB
		pg bool
	}
	txn struct {
		*sql.Tx
		pg bool
	}
)

func (d *database) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	return d.DB.ExecContext(ctx, bind(d.pg, q), values(args)...)
}

func (d *database) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return d.DB.QueryContext(ctx, bind(d.pg, q), values(args)...)
}

func (d *database) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	return d.DB.QueryRowContext(ctx, bind(d.pg, q), values(args)...)
}

func (t *txn) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	return t.Tx.ExecContext(ctx, bind(t.pg, q), values(args)...)
}

func (t *txn) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return t.Tx.QueryContext(ctx, bind(t.pg, q), values(args)...)
}

func (t *txn) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	return t.Tx.QueryRowContext(ctx, bind(t.pg, q), values(args)...)
}

// bind numbers the placeholders for Postgres. No query has a "?" in a literal.
func bind(pg bool, q string) string {
	if !pg || !strings.Contains(q, "?") {
		return q
	}
	var b strings.Builder
	n := 0
	for {
		before, after, found := strings.Cut(q, "?")
		b.WriteString(before)
		if !found {
			return b.String()
		}
		n++
		b.WriteString("$" + strconv.Itoa(n))
		q = after
	}
}

// values makes both databases store the same thing: truth values as 0 and 1,
// and text without what Postgres refuses, zero characters and broken UTF-8.
func values(args []any) []any {
	out := make([]any, len(args))
	for i, a := range args {
		switch v := a.(type) {
		case bool:
			out[i] = number(v)
		case *bool:
			if v == nil {
				out[i] = nil
			} else {
				out[i] = number(*v)
			}
		case string:
			out[i] = CleanText(v)
		case *string:
			if v == nil {
				out[i] = nil
			} else {
				out[i] = CleanText(*v)
			}
		default:
			out[i] = a
		}
	}
	return out
}

func number(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// CleanText returns s as it will be stored.
func CleanText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

// idList is a subquery for the ids in a JSON list given as its one value.
func (d *database) idList() string {
	if d.pg {
		return "SELECT CAST(value AS BIGINT) FROM json_array_elements_text(CAST(? AS JSON))"
	}
	return "SELECT value FROM json_each(?)"
}

// jsonRows makes the objects of a JSON list, given as its one value, into rows
// "v" with the column "value".
func (t *txn) jsonRows() string {
	if t.pg {
		return "json_array_elements(CAST(? AS JSON)) AS v(value)"
	}
	return "json_each(?) AS v"
}

// textList is the same for a list of strings.
func (d *database) textList() string {
	if d.pg {
		return "SELECT value FROM json_array_elements_text(CAST(? AS JSON))"
	}
	return "SELECT value FROM json_each(?)"
}
