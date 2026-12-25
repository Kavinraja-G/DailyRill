package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/auth"
)

// What a login needs to remember between two requests is kept in the database
// and not in memory, because the second request may reach another copy of the server.

const (
	freeFailures     = 5
	baseLockout      = 30 * time.Second
	maxLockout       = 15 * time.Minute
	forgetFailures   = time.Hour
	maxPendingLogins = 10_000
)

// digest keeps addresses, names and secrets out of the tables below.
func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Attempt counts one password guess for key, before it is checked. After five
// it returns how long key has to wait, which doubles with every further guess.
func (s *Store) Attempt(ctx context.Context, key string, now time.Time) (wait time.Duration, err error) {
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
		if _, err := tx.ExecContext(ctx, "DELETE FROM login_attempts WHERE last_at <= ?", now.Add(-forgetFailures).Unix()); err != nil {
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
		if err := tx.QueryRowContext(ctx, `INSERT INTO login_attempts (key, failures, last_at) VALUES (?, 1, ?)
			ON CONFLICT (key) DO UPDATE SET failures = login_attempts.failures + 1, last_at = excluded.last_at RETURNING failures`,
			key, now.Unix()).Scan(&failures); err != nil {
			return err
		}
		if failures < freeFailures {
			return nil
		}
		lockout := baseLockout
		for i := freeFailures; i < failures && lockout < maxLockout; i++ {
			lockout *= 2
		}
		_, err = tx.ExecContext(ctx, "UPDATE login_attempts SET blocked_until = ? WHERE key = ?", now.Add(min(lockout, maxLockout)).Unix(), key)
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

// SavePending remembers an OIDC login that was started.
func (s *Store) SavePending(ctx context.Context, state string, p auth.PendingLogin, now time.Time) error {
	return s.write(ctx, func(tx *txn) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM oidc_logins WHERE expires_at <= ?", now.Unix()); err != nil {
			return err
		}
		// Anyone can start logins, so there is a limit. The oldest go first.
		if _, err := tx.ExecContext(ctx, "DELETE FROM oidc_logins WHERE state IN (SELECT state FROM oidc_logins ORDER BY expires_at DESC, state LIMIT 1000 OFFSET ?)",
			maxPendingLogins-1); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO oidc_logins (state, nonce, verifier, link_user_id, expires_at) VALUES (?, ?, ?, ?, ?)",
			digest(state), p.Nonce, p.Verifier, p.LinkUserID, p.Expires.Unix())
		return err
	})
}

// TakePending returns a started login and removes it, so that it works only
// once. An unknown state gives ErrNotFound.
func (s *Store) TakePending(ctx context.Context, state string) (p auth.PendingLogin, err error) {
	var expires int64
	err = s.write(ctx, func(tx *txn) error {
		return tx.QueryRowContext(ctx, "DELETE FROM oidc_logins WHERE state = ? RETURNING nonce, verifier, link_user_id, expires_at",
			digest(state)).Scan(&p.Nonce, &p.Verifier, &p.LinkUserID, &expires)
	})
	p.Expires = time.Unix(expires, 0)
	return p, err
}
