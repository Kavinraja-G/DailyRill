package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"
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
	s := &Store{w: w, address: address}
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
	q := u.Query()
	if readOnly {
		q.Set("default_transaction_read_only", "on")
	} else {
		// If this machine disappears in the middle of a write, Postgres must give
		// up on it soon, because the writes of all other copies wait for that one.
		q.Set("idle_in_transaction_session_timeout", "15s")
	}
	u.RawQuery = q.Encode()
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

const leaderCheck = 5 * time.Second

// Lead runs work in one copy of the server at a time, until ctx ends. If that
// copy stops or loses its connection, another takes over within seconds. For a
// moment both may be at work, so work has to stand that.
//
// SQLite allows only one copy, see Lock, so there work simply runs.
func (s *Store) Lead(ctx context.Context, log *slog.Logger, work func(context.Context)) {
	if !s.w.pg {
		work(ctx)
		return
	}
	for ctx.Err() == nil {
		if err := s.leadOnce(ctx, log, work); err != nil && ctx.Err() == nil {
			log.Warn("no connection to find out which server fetches the feeds; trying again", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(leaderCheck):
		}
	}
}

// leadOnce waits for the lock, works while it has it, and gives it back.
func (s *Store) leadOnce(ctx context.Context, log *slog.Logger, work func(context.Context)) error {
	conn, err := pgx.Connect(ctx, s.address) // the lock lives as long as this connection
	if err != nil {
		return err
	}
	defer closeConn(conn)
	// If this machine disappears, Postgres should notice within seconds, not hours.
	if _, err := conn.Exec(ctx, "SET tcp_keepalives_idle = 5; SET tcp_keepalives_interval = 5; SET tcp_keepalives_count = 2"); err != nil {
		return err
	}
	for leading := false; ; {
		if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock("+pgServerLock+")").Scan(&leading); err != nil {
			return err
		}
		if leading {
			break
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(leaderCheck):
		}
	}
	log.Info("this server fetches the feeds")
	workCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); work(workCtx) }()
	defer func() { stop(); <-done }()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(leaderCheck):
		}
		pingCtx, cancel := context.WithTimeout(ctx, leaderCheck)
		err := conn.Ping(pingCtx)
		cancel()
		if err != nil {
			return err
		}
	}
}

const pgChannel = "'dailyrill_' || md5(current_schema())"

// Notify sends a message to all copies of the server that Listen, including this one.
func (s *Store) Notify(ctx context.Context, message string) error {
	_, err := s.r.ExecContext(ctx, "SELECT pg_notify("+pgChannel+", ?)", message)
	return err
}

// Listen receives messages until the connection is lost or ctx ends.
func (s *Store) Listen(ctx context.Context, connected func(), receive func(message string)) error {
	return s.listen(ctx, time.Minute, connected, receive)
}

func (s *Store) listen(ctx context.Context, checkEvery time.Duration, connected func(), receive func(message string)) error {
	conn, err := pgx.Connect(ctx, s.address)
	if err != nil {
		return err
	}
	defer closeConn(conn)
	var channel string
	if err := conn.QueryRow(ctx, "SELECT "+pgChannel).Scan(&channel); err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{channel}.Sanitize()); err != nil {
		return err
	}
	connected()
	for {
		// Checked now and then, because a connection can die in silence.
		waitCtx, cancel := context.WithTimeout(ctx, checkEvery)
		n, err := conn.WaitForNotification(waitCtx)
		cancel()
		switch {
		case err == nil:
			receive(n.Payload)
		case ctx.Err() != nil:
			return ctx.Err()
		case waitCtx.Err() != nil && !conn.IsClosed():
			pingCtx, cancel := context.WithTimeout(ctx, leaderCheck)
			err := conn.Ping(pingCtx)
			cancel()
			if err != nil {
				return err
			}
		default:
			return err
		}
	}
}

func closeConn(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn.Close(ctx)
}
