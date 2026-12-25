package store

import (
	"context"
	"crypto/rand"
	"errors"
	"time"
)

// SecondFactor is what an account asks for after the password. It asks as soon
// as there is an authenticator app or a passkey.
type SecondFactor struct {
	App           bool      `json:"app"`
	Passkeys      []Passkey `json:"passkeys"`
	RecoveryCodes int       `json:"recovery_codes"` // left
}

type Passkey struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`

	CredentialID []byte `json:"-"`
	Credential   string `json:"-"`
}

const maxPasskeys = 20

var ErrTooManyPasskeys = errors.New("an account can have 20 passkeys")

func scanPasskey(sc scanner) (p Passkey, err error) {
	var created int64
	var used *int64
	err = sc.Scan(&p.ID, &p.Name, &created, &used, &p.CredentialID, &p.Credential)
	p.CreatedAt = unix(created)
	if used != nil {
		t := unix(*used)
		p.LastUsedAt = &t
	}
	return p, translate(err)
}

const passkeyCols = "p.id, p.name, p.created_at, p.last_used_at, p.credential_id, p.credential"

func (s *Store) SecondFactor(ctx context.Context, userID int64) (f SecondFactor, err error) {
	if err := s.r.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM app_codes WHERE user_id = ?),
		(SELECT count(*) FROM recovery_codes WHERE user_id = ?)`, userID, userID).Scan(&f.App, &f.RecoveryCodes); err != nil {
		return f, err
	}
	rows, err := s.r.QueryContext(ctx, "SELECT "+passkeyCols+" FROM passkeys p WHERE p.user_id = ? ORDER BY p.id", userID)
	f.Passkeys, err = collect(rows, err, scanPasskey)
	return f, err
}

func hasSecondFactor(ctx context.Context, tx *txn, userID int64) (has bool, err error) {
	err = tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM app_codes WHERE user_id = ?) OR EXISTS (SELECT 1 FROM passkeys WHERE user_id = ?)", userID, userID).Scan(&has)
	return has, err
}

// changeFactors runs change. If that turns the second factor on, it saves the
// recovery codes; if off, it removes them. In both cases the user is logged out
// everywhere but in the session keep. turnedOn says whether the codes are in use.
func (s *Store) changeFactors(ctx context.Context, userID int64, keep []byte, codes []string, change func(*txn) error) (turnedOn bool, err error) {
	err = s.write(ctx, func(tx *txn) error {
		before, err := hasSecondFactor(ctx, tx, userID)
		if err != nil {
			return err
		}
		if err := change(tx); err != nil {
			return err
		}
		after, err := hasSecondFactor(ctx, tx, userID)
		if err != nil || before == after {
			return err
		}
		turnedOn = after
		if err := saveRecoveryCodes(ctx, tx, userID, codes); err != nil {
			return err
		}
		return endLogins(ctx, tx, userID, keep)
	})
	return turnedOn, err
}

// endLogins logs a user out everywhere but in the session keep, and stops what
// they, or someone else in their name, have started.
func endLogins(ctx context.Context, tx *txn, userID int64, keep []byte) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ? AND token_hash IS DISTINCT FROM ?", userID, keep); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM pending WHERE user_id = ?", userID)
	return err
}

func saveRecoveryCodes(ctx context.Context, tx *txn, userID int64, hashes []string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM recovery_codes WHERE user_id = ?", userID); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := tx.ExecContext(ctx, "INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)", userID, h); err != nil {
			return err
		}
	}
	return nil
}

// AddApp saves the locked secret of an authenticator app after its first code,
// which was for step. An app that was there before is replaced.
func (s *Store) AddApp(ctx context.Context, userID int64, locked string, step int64, codes []string, keep []byte) (turnedOn bool, err error) {
	return s.changeFactors(ctx, userID, keep, codes, func(tx *txn) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO app_codes (user_id, secret, last_step, created_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (user_id) DO UPDATE SET secret = excluded.secret, last_step = excluded.last_step, created_at = excluded.created_at`,
			userID, locked, step, time.Now().Unix())
		return err
	})
}

func (s *Store) RemoveApp(ctx context.Context, userID int64, keep []byte) error {
	_, err := s.changeFactors(ctx, userID, keep, nil, func(tx *txn) error {
		return mustAffect(tx.ExecContext(ctx, "DELETE FROM app_codes WHERE user_id = ?", userID))
	})
	return err
}

func (s *Store) AppSecret(ctx context.Context, userID int64) (locked string, err error) {
	err = s.r.QueryRowContext(ctx, "SELECT secret FROM app_codes WHERE user_id = ?", userID).Scan(&locked)
	return locked, translate(err)
}

// AnyAppSecret helps to find out whether the server has the right key.
func (s *Store) AnyAppSecret(ctx context.Context) (userID int64, locked string, err error) {
	err = s.r.QueryRowContext(ctx, "SELECT user_id, secret FROM app_codes ORDER BY user_id LIMIT 1").Scan(&userID, &locked)
	return userID, locked, translate(err)
}

// UseAppStep returns ErrNotFound if a code of this time or a later one was used
// before, also by another server a moment ago.
func (s *Store) UseAppStep(ctx context.Context, userID, step int64) error {
	return s.write(ctx, func(tx *txn) error {
		return mustAffect(tx.ExecContext(ctx, "UPDATE app_codes SET last_step = ? WHERE user_id = ? AND last_step < ?", step, userID, step))
	})
}

// UseRecoveryCode removes a code, and returns ErrNotFound if there is no such one.
func (s *Store) UseRecoveryCode(ctx context.Context, userID int64, hash string) error {
	return s.write(ctx, func(tx *txn) error {
		return mustAffect(tx.ExecContext(ctx, "DELETE FROM recovery_codes WHERE user_id = ? AND code_hash = ?", userID, hash))
	})
}

func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID int64, hashes []string) error {
	return s.write(ctx, func(tx *txn) error {
		if has, err := hasSecondFactor(ctx, tx, userID); err != nil {
			return err
		} else if !has {
			return ErrNotFound
		}
		return saveRecoveryCodes(ctx, tx, userID, hashes)
	})
}

// PasskeyHandle returns the random id that passkeys have for this user.
func (s *Store) PasskeyHandle(ctx context.Context, userID int64) (handle []byte, err error) {
	fresh := make([]byte, 32)
	rand.Read(fresh)
	err = s.write(ctx, func(tx *txn) error {
		return tx.QueryRowContext(ctx, "UPDATE users SET passkey_handle = COALESCE(passkey_handle, ?) WHERE id = ? RETURNING passkey_handle", fresh, userID).Scan(&handle)
	})
	return handle, err
}

func (s *Store) AddPasskey(ctx context.Context, userID int64, p Passkey, codes []string, keep []byte) (turnedOn bool, err error) {
	return s.changeFactors(ctx, userID, keep, codes, func(tx *txn) error {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM passkeys WHERE user_id = ?", userID).Scan(&n); err != nil {
			return err
		} else if n >= maxPasskeys {
			return ErrTooManyPasskeys
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO passkeys (user_id, credential_id, credential, name, created_at) VALUES (?, ?, ?, ?, ?)",
			userID, p.CredentialID, p.Credential, p.Name, time.Now().Unix())
		return err
	})
}

func (s *Store) RemovePasskey(ctx context.Context, userID, id int64, keep []byte) error {
	_, err := s.changeFactors(ctx, userID, keep, nil, func(tx *txn) error {
		return mustAffect(tx.ExecContext(ctx, "DELETE FROM passkeys WHERE id = ? AND user_id = ?", id, userID))
	})
	return err
}

// PasskeyOwner finds the user and the passkey for a login.
func (s *Store) PasskeyOwner(ctx context.Context, credentialID []byte) (u User, handle []byte, p Passkey, err error) {
	if p, err = scanPasskey(s.r.QueryRowContext(ctx, "SELECT "+passkeyCols+" FROM passkeys p WHERE p.credential_id = ?", credentialID)); err != nil {
		return u, nil, p, err
	}
	u, err = scanUser(withMore{s.r.QueryRowContext(ctx, "SELECT "+userCols+", u.passkey_handle FROM users u JOIN passkeys p ON p.user_id = u.id WHERE p.id = ?", p.ID), []any{&handle}})
	return u, handle, p, err
}

// UsePasskey notes a login. It fails if another login changed the passkey
// meanwhile, so that its counter cannot go backwards.
func (s *Store) UsePasskey(ctx context.Context, old Passkey, credential string) error {
	return s.write(ctx, func(tx *txn) error {
		return mustAffect(tx.ExecContext(ctx, "UPDATE passkeys SET credential = ?, last_used_at = ? WHERE id = ? AND credential = ?",
			credential, time.Now().Unix(), old.ID, old.Credential))
	})
}

// withMore lets a scan function that knows some columns read others after them.
type withMore struct {
	scanner
	more []any
}

func (m withMore) Scan(to ...any) error { return m.scanner.Scan(append(to, m.more...)...) }

// Session is a browser in which someone is logged in.
type Session struct {
	ID         int64     `json:"id"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	Browser    string    `json:"browser"` // as it calls itself
	Address    string    `json:"address"`
	Current    bool      `json:"current"`
}

const sessionCols = "x.id, x.created_at, x.last_seen_at, x.browser, x.address"

func (x *Session) fields(created, seen *int64) []any {
	return []any{&x.ID, created, seen, &x.Browser, &x.Address}
}

// NewSession is a login. The session that the browser had before ends.
type NewSession struct {
	TokenHash, Replaces []byte
	UserID              int64
	TTL                 time.Duration
	Browser, Address    string
}

func (s *Store) CreateSession(ctx context.Context, n NewSession) error {
	now := time.Now()
	return s.write(ctx, func(tx *txn) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ? OR token_hash = ?", now.Unix(), n.Replaces); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at, last_seen_at, browser, address)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, n.TokenHash, n.UserID, now.Unix(), now.Add(n.TTL).Unix(), now.Unix(), truncate(n.Browser, 300), n.Address)
		return err
	})
}

// SessionUser returns the user behind a live session of an enabled account.
func (s *Store) SessionUser(ctx context.Context, tokenHash []byte) (u User, x Session, err error) {
	var created, seen int64
	u, err = scanUser(withMore{s.r.QueryRowContext(ctx, "SELECT "+userCols+", "+sessionCols+` FROM sessions x JOIN users u ON u.id = x.user_id
		WHERE x.token_hash = ? AND x.expires_at > ? AND u.disabled = 0`, tokenHash, time.Now().Unix()), x.fields(&created, &seen)})
	x.CreatedAt, x.LastSeenAt = unix(created), unix(seen)
	return u, x, err
}

// SawSession notes that a session is in use, and from where.
func (s *Store) SawSession(ctx context.Context, id int64, address string) error {
	return s.write(ctx, func(tx *txn) error {
		_, err := tx.ExecContext(ctx, "UPDATE sessions SET last_seen_at = ?, address = ? WHERE id = ?", time.Now().Unix(), address, id)
		return err
	})
}

// Sessions lists where a user is logged in, last used first.
func (s *Store) Sessions(ctx context.Context, userID int64) ([]Session, error) {
	rows, err := s.r.QueryContext(ctx, "SELECT "+sessionCols+" FROM sessions x WHERE x.user_id = ? AND x.expires_at > ? ORDER BY x.last_seen_at DESC, x.id DESC", userID, time.Now().Unix())
	return collect(rows, err, func(sc scanner) (x Session, err error) {
		var created, seen int64
		err = sc.Scan(x.fields(&created, &seen)...)
		x.CreatedAt, x.LastSeenAt = unix(created), unix(seen)
		return x, err
	})
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	return s.write(ctx, func(tx *txn) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", tokenHash)
		return err
	})
}

// EndSession logs one browser out, and EndOtherSessions all but the one with
// the token hash keep.
func (s *Store) EndSession(ctx context.Context, userID, id int64) error {
	return s.write(ctx, func(tx *txn) error {
		return mustAffect(tx.ExecContext(ctx, "DELETE FROM sessions WHERE id = ? AND user_id = ?", id, userID))
	})
}

func (s *Store) EndOtherSessions(ctx context.Context, userID int64, keep []byte) error {
	return s.write(ctx, func(tx *txn) error { return endLogins(ctx, tx, userID, keep) })
}
