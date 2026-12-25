package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

const minPostgres = 15

// Locks are named after the schema, so that several installations can share a database.
const (
	pgWriteLock  = "hashtextextended('dailyrill write ' || current_schema(), 0)"
	pgServerLock = "hashtextextended('dailyrill server ' || current_schema(), 0)"
)

// OpenPostgres opens the database at address, creating or upgrading its tables.
//
// Like with SQLite, one transaction writes at a time while reads run beside it.
// The code above can therefore check something and then act on it, article ids
// and change numbers become visible in order, and writers cannot deadlock.
func OpenPostgres(ctx context.Context, address string) (*Store, error) {
	return openPostgresWith(ctx, address, migrationFiles)
}

func openPostgresWith(ctx context.Context, address string, migrations fs.FS) (*Store, error) {
	w, err := openPool(address, false)
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	s := &Store{w: w}
	if err := s.preparePostgres(ctx, migrations); err != nil {
		w.Close()
		return nil, fmt.Errorf("open Postgres: %w", err)
	}
	if s.r, err = openPool(address, true); err != nil {
		w.Close()
		return nil, err
	}
	s.r.SetMaxOpenConns(8)
	s.r.SetMaxIdleConns(2)
	return s, nil
}

func openPool(address string, readOnly bool) (*database, error) {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return nil, errors.New("the Postgres address must look like postgres://user:password@host/database")
	}
	if readOnly {
		q := u.Query()
		q.Set("default_transaction_read_only", "on")
		u.RawQuery = q.Encode()
	}
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		return nil, err
	}
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetConnMaxIdleTime(5 * time.Minute)
	return &database{db, true}, nil
}

func (s *Store) preparePostgres(ctx context.Context, migrations fs.FS) error {
	var version int
	if err := s.w.QueryRowContext(ctx, "SELECT current_setting('server_version_num')::int / 10000").Scan(&version); err != nil {
		return err
	}
	if version < minPostgres {
		return fmt.Errorf("DailyRill needs Postgres %d or newer; this is %d", minPostgres, version)
	}
	err := s.write(ctx, func(tx *txn) error {
		_, err := tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)")
		return err
	})
	if err != nil {
		return err
	}
	return s.migrate(ctx, migrations, "postgres")
}

// LockPostgres makes sure one server uses the database at a time.
func LockPostgres(ctx context.Context, address string) (unlock func(), err error) {
	db, err := openPool(address, false)
	if err != nil {
		return nil, err
	}
	// The lock lives as long as this one connection.
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	var ok bool
	if err := db.QueryRowContext(ctx, "SELECT pg_try_advisory_lock("+pgServerLock+")").Scan(&ok); err != nil {
		db.Close()
		return nil, err
	}
	if !ok {
		db.Close()
		return nil, errors.New("the Postgres database is in use by a running DailyRill server")
	}
	return func() { db.Close() }, nil
}
