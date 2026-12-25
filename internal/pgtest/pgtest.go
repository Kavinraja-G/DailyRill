// Package pgtest lets tests run against Postgres.
//
// Without DAILYRILL_TEST_POSTGRES they use SQLite. `make test-postgres` sets it
// to a throwaway server and runs the same tests again.
package pgtest

import (
	"crypto/rand"
	"database/sql"
	"net/url"
	"os"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// URL returns the address of an empty schema that is dropped after the test, or
// "" if the tests run on SQLite.
func URL(t testing.TB) string {
	t.Helper()
	address := os.Getenv("DAILYRILL_TEST_POSTGRES")
	if address == "" {
		return ""
	}
	return New(t, address)
}

// New makes the schema on a given server.
func New(t testing.TB, address string) string {
	t.Helper()
	schema := "test_" + strings.ToLower(rand.Text())
	run := func(query string) {
		db, err := sql.Open("pgx", address)
		if err == nil {
			_, err = db.Exec(query)
			db.Close()
		}
		if err != nil {
			t.Errorf("%s: %v", query, err)
		}
	}
	run("CREATE SCHEMA " + schema)
	t.Cleanup(func() { run("DROP SCHEMA " + schema + " CASCADE") })
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}
