// Package store keeps all DailyRill data in SQLite. No SQL lives outside it.
//
// Every method that touches user data takes the user's id and filters by it,
// so a caller cannot reach another user's rows by guessing an id.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrConflict  = errors.New("already exists")
	ErrLastAdmin = errors.New("this is the last active admin")
	ErrCycle     = errors.New("a folder cannot be moved into itself")
	ErrInUse     = errors.New("the data folder is in use by a running DailyRill server")
)

//go:embed migrations
var migrationFiles embed.FS

// Store is safe for concurrent use. Writes share a single connection and queue
// in Go: SQLite allows only one at a time, and Postgres follows the same rule.
type Store struct {
	w, r    *database
	dir     string // of SQLite
	address string // of Postgres

	// KeepBackups is how many Backup leaves on disk, not counting those from
	// before an upgrade.
	KeepBackups int
	backups     backupState
}

const dbName = "dailyrill.db"

func dsn(path string, pragmas ...string) string {
	q := url.Values{"_txlock": {"immediate"}}
	for _, p := range append([]string{
		"busy_timeout(10000)", // the CLI may write while the server runs
		"foreign_keys(1)",
		"journal_mode(WAL)",
		"synchronous(FULL)", // a commit is on disk before we answer
		"fullfsync(1)",      // macOS only: also flush the drive's own cache
	}, pragmas...) {
		q.Add("_pragma", p)
	}
	return fileURI(path, q.Encode())
}

// fileURI escapes path, so that a "?", "#" or "%" in a folder name stays part
// of the name.
func fileURI(path, query string) string {
	return (&url.URL{Scheme: "file", OmitHost: true, Path: filepath.ToSlash(path), RawQuery: query}).String()
}

// Open opens the database in dir, creating or upgrading it as needed.
// An existing database is backed up before it is upgraded.
func Open(ctx context.Context, dir string) (*Store, error) {
	return openWith(ctx, dir, migrationFiles)
}

func openWith(ctx context.Context, dir string, migrations fs.FS) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, dbName)
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, err
	}
	w := &database{DB: db}
	w.SetMaxOpenConns(1)
	s := &Store{w: w, dir: dir, KeepBackups: keepBackups}
	if err := s.migrate(ctx, migrations, "sqlite"); err != nil {
		w.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		w.Close()
		return nil, err
	}
	if db, err = sql.Open("sqlite", dsn(path, "query_only(1)")); err != nil {
		w.Close()
		return nil, err
	}
	s.r = &database{DB: db}
	s.r.SetMaxOpenConns(4)
	s.r.SetMaxIdleConns(2)
	return s, nil
}

// OnPostgres reports which database this is.
func (s *Store) OnPostgres() bool { return s.w.pg }

func (s *Store) Close() error { return errors.Join(s.r.Close(), s.w.Close()) }

// Ping reports whether the database can be read.
func (s *Store) Ping(ctx context.Context) error {
	var n int
	return s.r.QueryRowContext(ctx, "SELECT 1 FROM meta LIMIT 1").Scan(&n)
}

func (s *Store) migrate(ctx context.Context, migrations fs.FS, kind string) error {
	names, err := fs.Glob(migrations, "migrations/"+kind+"/*.sql")
	if err != nil {
		return err
	}
	read := "PRAGMA user_version"
	if s.w.pg {
		read = "SELECT COALESCE(max(version), 0) FROM schema_version"
	}
	var version int
	if err := s.w.QueryRowContext(ctx, read).Scan(&version); err != nil {
		return err
	}
	if version > len(names) {
		return fmt.Errorf("the database was made by a newer DailyRill (schema %d, this version knows %d)", version, len(names))
	}
	if version > 0 && version < len(names) && !s.w.pg {
		if _, err := s.backup(ctx, fmt.Sprintf("%s%d-", preUpgradePrefix, version)); err != nil {
			return fmt.Errorf("backup before upgrade: %w", err)
		}
		if err := prune(s.backupDir(), preUpgradePrefix, keepPreUpgrade); err != nil {
			return err
		}
	}
	for i := version; i < len(names); i++ {
		script, err := fs.ReadFile(migrations, names[i])
		if err != nil {
			return err
		}
		err = s.write(ctx, func(tx *txn) error {
			if tx.pg {
				// Another process may have got here first.
				var now int
				if err := tx.QueryRowContext(ctx, read).Scan(&now); err != nil || now > i {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, string(script)); err != nil {
				return err
			}
			set := fmt.Sprintf("PRAGMA user_version = %d", i+1)
			if tx.pg {
				set = fmt.Sprintf("INSERT INTO schema_version VALUES (%d)", i+1)
			}
			_, err := tx.ExecContext(ctx, set)
			return err
		})
		if err != nil {
			return fmt.Errorf("%s: %w", names[i], err)
		}
	}
	return nil
}

func (s *Store) write(ctx context.Context, fn func(*txn) error) error {
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if s.w.pg {
		// The single connection orders the writes of this process; this lock
		// those of others, such as the command line.
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock("+pgWriteLock+")"); err != nil {
			return err
		}
	}
	if err := fn(&txn{tx, s.w.pg}); err != nil {
		return translate(err)
	}
	return translate(tx.Commit())
}

func translate(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	var p *pgconn.PgError
	if errors.As(err, &p) && p.Code == "23505" { // unique_violation
		return ErrConflict
	}
	var e *sqlite.Error
	if errors.As(err, &e) && e.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
		return ErrConflict
	}
	return err
}

// mustAffect turns "no row matched" into ErrNotFound.
func mustAffect(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

func nextSeq(ctx context.Context, tx *txn) (seq int64, err error) {
	err = tx.QueryRowContext(ctx, "UPDATE meta SET value = value + 1 WHERE key = 'change_seq' RETURNING value").Scan(&seq)
	return seq, err
}

func unix(sec int64) time.Time { return time.Unix(sec, 0).UTC() }

type scanner interface{ Scan(...any) error }

func collect[T any](rows *sql.Rows, err error, scan func(scanner) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
