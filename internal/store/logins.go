package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/auth"
)

// What a login needs to remember between two requests is kept in the database
// and not in memory, because the second request may reach another copy of the server.

const (
	freeFailures = 5
	baseLockout  = 30 * time.Second
	maxPending   = 10_000 // of each kind
)

// Limits say how long someone waits at most after failures, and when these are
// forgotten, which must be later.
type Limits struct{ MaxWait, Forget time.Duration }

var (
	PasswordLimits = Limits{15 * time.Minute, time.Hour}
	// Whoever fails here knows the password already, so there is no hurry. Failures
	// are remembered for long, or pausing would be the fastest way to guess. A
	// right code makes them forgotten at once.
	SecondStepLimits = Limits{24 * time.Hour, 30 * 24 * time.Hour}
)

// digest keeps addresses, names and secrets out of the tables below.
func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Attempt counts one password guess for key, before it is checked. After five
// it returns how long key has to wait, which doubles with every further guess.
func (s *Store) Attempt(ctx context.Context, key string, limits Limits, now time.Time) (wait time.Duration, err error) {
	key = digest(key)
	var until int64
	const blocked = "SELECT blocked_until FROM login_attempts WHERE key = ?"
	// Someone who is locked out must not cause a write with every guess.
	err = translate(s.r.QueryRowContext(ctx, blocked, key).Scan(&until))
	if err == nil && until > now.Unix() {
		return time.Unix(until, 0).Sub(now), nil
	} else if err != nil && !errors.Is(err, ErrNotFound) {
		return 0, err
	}
	err = s.write(ctx, func(tx *txn) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM login_attempts WHERE forget_at <= ?", now.Unix()); err != nil {
			return err
		}
		until = 0
		err := translate(tx.QueryRowContext(ctx, blocked, key).Scan(&until))
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if until > now.Unix() {
			wait = time.Unix(until, 0).Sub(now)
			return nil
		}
		var failures int
		if err := tx.QueryRowContext(ctx, `INSERT INTO login_attempts (key, failures, forget_at) VALUES (?, 1, ?)
			ON CONFLICT (key) DO UPDATE SET failures = login_attempts.failures + 1, forget_at = excluded.forget_at RETURNING failures`,
			key, now.Add(limits.Forget).Unix()).Scan(&failures); err != nil {
			return err
		}
		if failures < freeFailures {
			return nil
		}
		lockout := baseLockout
		for i := freeFailures; i < failures && lockout < limits.MaxWait; i++ {
			lockout *= 2
		}
		_, err = tx.ExecContext(ctx, "UPDATE login_attempts SET blocked_until = ? WHERE key = ?", now.Add(min(lockout, limits.MaxWait)).Unix(), key)
		return err
	})
	return wait, err
}

// ForgetAttempts is called after a correct password.
func (s *Store) ForgetAttempts(ctx context.Context, key string) error {
	return s.write(ctx, func(tx *txn) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM login_attempts WHERE key = ?", digest(key))
		return err
	})
}

// SavePending remembers what was started, by a token. The same token replaces
// what it stood for.
func (s *Store) SavePending(ctx context.Context, token string, p auth.Pending, now time.Time) error {
	return s.write(ctx, func(tx *txn) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM pending WHERE kind = ? AND expires_at <= ?", p.Kind, now.Unix()); err != nil {
			return err
		}
		// Anyone can start logins, so there is a limit. The oldest go first.
		if _, err := tx.ExecContext(ctx, "DELETE FROM pending WHERE key IN (SELECT key FROM pending WHERE kind = ? ORDER BY expires_at DESC, key LIMIT 1000 OFFSET ?)",
			p.Kind, maxPending-1); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO pending (key, kind, user_id, data, expires_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (key) DO UPDATE SET user_id = excluded.user_id, data = excluded.data, expires_at = excluded.expires_at`,
			pendingKey(p.Kind, token), p.Kind, p.UserID, p.Data, p.Expires.Unix())
		return err
	})
}

func pendingKey(kind, token string) string { return digest(kind + "\x00" + token) }

func scanPending(row *sql.Row, now time.Time) (p auth.Pending, err error) {
	var expires int64
	err = translate(row.Scan(&p.Kind, &p.UserID, &p.Data, &expires))
	if p.Expires = time.Unix(expires, 0); err == nil && !now.Before(p.Expires) {
		return auth.Pending{}, ErrNotFound
	}
	return p, err
}

// TakePending returns what was started and removes it, so that it works only
// once. What is unknown or too old gives ErrNotFound.
func (s *Store) TakePending(ctx context.Context, kind, token string, now time.Time) (p auth.Pending, err error) {
	// Looked up first, because anyone can send made-up tokens and only one
	// write happens at a time.
	if _, err := s.Pending(ctx, kind, token, now); err != nil {
		return p, err
	}
	err = s.write(ctx, func(tx *txn) error {
		p, err = scanPending(tx.QueryRowContext(ctx, "DELETE FROM pending WHERE key = ? RETURNING kind, user_id, data, expires_at", pendingKey(kind, token)), now)
		return err
	})
	return p, err
}

// Pending returns what was started and keeps it.
func (s *Store) Pending(ctx context.Context, kind, token string, now time.Time) (auth.Pending, error) {
	return scanPending(s.r.QueryRowContext(ctx, "SELECT kind, user_id, data, expires_at FROM pending WHERE key = ?", pendingKey(kind, token)), now)
}
