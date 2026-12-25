package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type User struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	IsAdmin      bool      `json:"is_admin"`
	Disabled     bool      `json:"disabled"`
	HasPassword  bool      `json:"has_password"`
	OIDCLinked   bool      `json:"oidc_linked"`
	TwoFactor    bool      `json:"two_factor"`
	CreatedAt    time.Time `json:"created_at"`
}

const userCols = `u.id, u.username, u.password_hash, u.is_admin, u.disabled, u.created_at,
	EXISTS (SELECT 1 FROM identities i WHERE i.user_id = u.id),
	EXISTS (SELECT 1 FROM app_codes c WHERE c.user_id = u.id) OR EXISTS (SELECT 1 FROM passkeys k WHERE k.user_id = u.id)`

func scanUser(sc scanner) (User, error) {
	var u User
	var created int64
	err := sc.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.IsAdmin, &u.Disabled, &created, &u.OIDCLinked, &u.TwoFactor)
	u.HasPassword, u.CreatedAt = u.PasswordHash != "", unix(created)
	return u, translate(err)
}

func (s *Store) HasUsers(ctx context.Context) (has bool, err error) {
	err = s.r.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM users)").Scan(&has)
	return has, err
}

func (s *Store) Users(ctx context.Context) ([]User, error) {
	rows, err := s.r.QueryContext(ctx, "SELECT "+userCols+" FROM users u ORDER BY u.username")
	return collect(rows, err, scanUser)
}

func (s *Store) User(ctx context.Context, id int64) (User, error) {
	return scanUser(s.r.QueryRowContext(ctx, "SELECT "+userCols+" FROM users u WHERE u.id = ?", id))
}

func (s *Store) UserByName(ctx context.Context, name string) (User, error) {
	return scanUser(s.r.QueryRowContext(ctx, "SELECT "+userCols+" FROM users u WHERE lower(u.username) = lower(?)", name))
}

func (s *Store) UserByIdentity(ctx context.Context, issuer, subject string) (User, error) {
	return scanUser(s.r.QueryRowContext(ctx, "SELECT "+userCols+
		" FROM users u JOIN identities x ON x.user_id = u.id WHERE x.issuer = ? AND x.subject = ?", issuer, subject))
}

func insertUser(ctx context.Context, tx *txn, name, hash string, admin bool) (User, error) {
	var id int64
	err := tx.QueryRowContext(ctx,
		"INSERT INTO users (username, password_hash, is_admin, created_at) VALUES (?, ?, ?, ?) RETURNING id",
		name, hash, admin, time.Now().Unix()).Scan(&id)
	if err != nil {
		return User{}, err
	}
	return scanUser(tx.QueryRowContext(ctx, "SELECT "+userCols+" FROM users u WHERE u.id = ?", id))
}

func (s *Store) CreateUser(ctx context.Context, name, hash string, admin bool) (u User, err error) {
	err = s.write(ctx, func(tx *txn) error { u, err = insertUser(ctx, tx, name, hash, admin); return err })
	return u, err
}

// CreateFirstAdmin fails with ErrConflict once any user exists.
func (s *Store) CreateFirstAdmin(ctx context.Context, name, hash string) (u User, err error) {
	err = s.write(ctx, func(tx *txn) error {
		var has bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM users)").Scan(&has); err != nil {
			return err
		}
		if has {
			return ErrConflict
		}
		u, err = insertUser(ctx, tx, name, hash, true)
		return err
	})
	return u, err
}

// CreateUserWithIdentity makes a passwordless account for a new OIDC user. If
// the name is taken it appends a number: a matching name never grants access
// to an existing account.
func (s *Store) CreateUserWithIdentity(ctx context.Context, name, issuer, subject string) (u User, err error) {
	err = s.write(ctx, func(tx *txn) error {
		candidate := name
		for i := 2; ; i++ {
			var taken bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE lower(username) = lower(?))", candidate).Scan(&taken); err != nil {
				return err
			}
			if !taken {
				break
			}
			candidate = fmt.Sprintf("%s-%d", name, i)
		}
		if u, err = insertUser(ctx, tx, candidate, "", false); err != nil {
			return err
		}
		u.OIDCLinked = true
		return linkIdentity(ctx, tx, u.ID, issuer, subject)
	})
	return u, err
}

func linkIdentity(ctx context.Context, tx *txn, userID int64, issuer, subject string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO identities (issuer, subject, user_id) VALUES (?, ?, ?)", issuer, subject, userID)
	return err
}

// LinkIdentity connects an OIDC identity to a user. Linking the same pair twice
// is fine. It gives ErrConflict if the identity belongs to someone else, or if the
// user has another one: nobody would notice a second way into their account.
func (s *Store) LinkIdentity(ctx context.Context, userID int64, issuer, subject string) error {
	return s.write(ctx, func(tx *txn) error {
		var owner int64
		err := tx.QueryRowContext(ctx, "SELECT user_id FROM identities WHERE issuer = ? AND subject = ?", issuer, subject).Scan(&owner)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			var other bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM identities WHERE user_id = ?)", userID).Scan(&other); err != nil {
				return err
			} else if other {
				return ErrConflict
			}
			return linkIdentity(ctx, tx, userID, issuer, subject)
		case err != nil:
			return err
		case owner != userID:
			return ErrConflict
		}
		return nil
	})
}

type UserUpdate struct {
	PasswordHash *string
	IsAdmin      *bool
	Disabled     *bool
	KeepSession  []byte // token hash that survives a password change
	// NoTwoFactor removes app, passkeys and recovery codes, for someone who lost them.
	NoTwoFactor bool
	// NoProvider removes the login at the OIDC provider. It needs a password.
	NoProvider bool
}

var ErrNoPassword = errors.New("the account has no password, so the login provider is the only way in")

// UpdateUser logs the user out everywhere when the password changes, the second
// factor or the login at a provider is removed, or the account is disabled.
func (s *Store) UpdateUser(ctx context.Context, id int64, up UserUpdate) (u User, err error) {
	err = s.write(ctx, func(tx *txn) error {
		_, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = COALESCE(?, password_hash),
			is_admin = COALESCE(?, is_admin), disabled = COALESCE(?, disabled) WHERE id = ?`,
			up.PasswordHash, up.IsAdmin, up.Disabled, id)
		if err != nil {
			return err
		}
		if up.NoTwoFactor {
			for _, table := range []string{"app_codes", "passkeys", "recovery_codes"} {
				if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE user_id = ?", id); err != nil {
					return err
				}
			}
		}
		if up.NoProvider {
			var hash string
			if err := tx.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id = ?", id).Scan(&hash); err != nil {
				return err
			} else if hash == "" {
				return ErrNoPassword
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM identities WHERE user_id = ?", id); err != nil {
				return err
			}
		}
		if up.PasswordHash != nil || up.NoTwoFactor || up.NoProvider || (up.Disabled != nil && *up.Disabled) {
			if err := endLogins(ctx, tx, id, up.KeepSession); err != nil {
				return err
			}
		}
		if u, err = scanUser(tx.QueryRowContext(ctx, "SELECT "+userCols+" FROM users u WHERE u.id = ?", id)); err != nil {
			return err
		}
		if up.IsAdmin == nil && up.Disabled == nil {
			return nil
		}
		return requireAdmin(ctx, tx)
	})
	return u, err
}

func requireAdmin(ctx context.Context, tx *txn) error {
	var ok bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE is_admin = 1 AND disabled = 0)").Scan(&ok)
	if err == nil && !ok {
		return ErrLastAdmin
	}
	return err
}

func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	return s.write(ctx, func(tx *txn) error {
		// Folders reference each other without a cascade, so clear them in order.
		for _, q := range []string{
			"DELETE FROM feeds WHERE user_id = ?",
			"UPDATE folders SET parent_id = NULL WHERE user_id = ?",
			"DELETE FROM folders WHERE user_id = ?",
		} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return err
			}
		}
		if err := mustAffect(tx.ExecContext(ctx, "DELETE FROM users WHERE id = ?", id)); err != nil {
			return err
		}
		return requireAdmin(ctx, tx)
	})
}
