package api

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Kavinraja-G/DailyRill/internal/auth"
	"github.com/Kavinraja-G/DailyRill/internal/store"
)

const (
	sessionCookie = "dailyrill_session"
	stateCookie   = "dailyrill_oidc"
	sessionTTL    = 90 * 24 * time.Hour
)

func (s *server) status(w http.ResponseWriter, r *http.Request) error {
	has, err := s.Store.HasUsers(r.Context())
	if err != nil {
		return err
	}
	var oidc any
	if s.OIDC != nil {
		oidc = map[string]string{"name": s.Config.OIDCName}
	}
	return writeJSON(w, http.StatusOK, map[string]any{
		"version": s.Version, "setup_required": !has, "password_login": s.Config.PasswordLogin, "oidc": oidc,
	})
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func cleanUsername(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 64 || strings.ContainsFunc(name, unicode.IsControl) {
		return "", badRequest("Choose a username of 1 to 64 characters.")
	}
	return name, nil
}

func (s *server) hash(r *http.Request, password, username string) (string, error) {
	if err := auth.ValidatePassword(password, username); err != nil {
		return "", badRequest(sentence(err.Error()))
	}
	return auth.HashPassword(r.Context(), password)
}

func (s *server) setup(w http.ResponseWriter, r *http.Request) error {
	var in credentials
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	errDone := &apiError{http.StatusConflict, "already_set_up", "DailyRill is already set up. Log in instead."}
	// Checked first so that nobody can make a set-up server hash passwords.
	if has, err := s.Store.HasUsers(r.Context()); err != nil {
		return err
	} else if has {
		return errDone
	}
	name, err := cleanUsername(in.Username)
	if err != nil {
		return err
	}
	hash, err := s.hash(r, in.Password, name)
	if err != nil {
		return err
	}
	u, err := s.Store.CreateFirstAdmin(r.Context(), name, hash)
	if errors.Is(err, store.ErrConflict) {
		return errDone
	} else if err != nil {
		return err
	}
	if err := s.startSession(w, r, u); err != nil {
		return err
	}
	return s.writeMe(w, r, http.StatusCreated, u)
}

func (s *server) login(w http.ResponseWriter, r *http.Request) error {
	if !s.Config.PasswordLogin {
		return &apiError{http.StatusForbidden, "password_login_off", "Password login is turned off on this server."}
	}
	var in credentials
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	// Counted per address and name, never per name alone: otherwise anyone
	// could lock a user out by guessing badly.
	key := s.clientIP(r) + "\x00" + strings.ToLower(strings.TrimSpace(in.Username))
	release, err := takeSlot(r, s.logins)
	if err != nil {
		return err
	}
	defer release()
	// Counted before the slow check, so parallel guesses all count.
	if wait, err := s.Store.Attempt(r.Context(), key, time.Now()); err != nil {
		return err
	} else if wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		return &apiError{http.StatusTooManyRequests, "too_many_attempts", "Too many attempts. Try again in " + wait.Round(time.Second).String() + "."}
	}
	u, err := s.Store.UserByName(r.Context(), strings.TrimSpace(in.Username))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	ok, err := auth.VerifyPassword(r.Context(), u.PasswordHash, in.Password)
	if err != nil {
		return err
	}
	if !ok || u.Disabled {
		return &apiError{http.StatusUnauthorized, "wrong_credentials", "The username or password is wrong."}
	}
	if err := s.Store.ForgetAttempts(r.Context(), key); err != nil {
		return err
	}
	if err := s.startSession(w, r, u); err != nil {
		return err
	}
	return s.writeMe(w, r, http.StatusOK, u)
}

// takeSlot waits until one of the slots is free.
func takeSlot(r *http.Request, slots chan struct{}) (release func(), err error) {
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
}

func (s *server) startSession(w http.ResponseWriter, r *http.Request, u store.User) error {
	token, hash, err := auth.NewToken()
	if err != nil {
		return err
	}
	if err := s.Store.CreateSession(r.Context(), hash, u.ID, sessionTTL); err != nil {
		return err
	}
	s.setCookie(w, r, sessionCookie, token, sessionTTL)
	return nil
}

// setCookie deletes the cookie when ttl is negative. Lax rather than Strict,
// because the identity provider's redirect must bring the cookies along.
func (s *server) setCookie(w http.ResponseWriter, r *http.Request, name, value string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: int(ttl.Seconds()),
		HttpOnly: true, Secure: s.isHTTPS(r), SameSite: http.SameSiteLaxMode})
}

func tokenHash(r *http.Request) []byte {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}
	return auth.HashToken(c.Value)
}

func (s *server) currentUser(r *http.Request) (store.User, error) {
	hash := tokenHash(r)
	if hash == nil {
		return store.User{}, errLoggedOut
	}
	u, err := s.Store.SessionUser(r.Context(), hash)
	if errors.Is(err, store.ErrNotFound) {
		return u, errLoggedOut
	}
	return u, err
}

func (s *server) logout(w http.ResponseWriter, r *http.Request, _ store.User) error {
	if err := s.Store.DeleteSession(r.Context(), tokenHash(r)); err != nil {
		return err
	}
	s.setCookie(w, r, sessionCookie, "", -time.Second)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) oidcStart(w http.ResponseWriter, r *http.Request) error {
	if s.OIDC == nil {
		return store.ErrNotFound
	}
	var linkTo int64
	if r.URL.Query().Get("link") == "1" {
		u, err := s.currentUser(r)
		if err != nil {
			return err
		}
		linkTo = u.ID
	}
	release, err := takeSlot(r, s.oidcStarts)
	if err != nil {
		return err
	}
	defer release()
	target, state, err := s.OIDC.Start(r.Context(), linkTo)
	if err != nil {
		s.Log.Error("could not reach the OIDC provider", "error", err)
		loginFailed(w, r, "provider_unavailable")
		return nil
	}
	s.setCookie(w, r, stateCookie, state, 10*time.Minute)
	http.Redirect(w, r, target, http.StatusSeeOther)
	return nil
}

func loginFailed(w http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(w, r, "/login?error="+url.QueryEscape(code), http.StatusSeeOther)
}

func (s *server) oidcCallback(w http.ResponseWriter, r *http.Request) error {
	if s.OIDC == nil {
		return store.ErrNotFound
	}
	q := r.URL.Query()
	browserState := ""
	if c, err := r.Cookie(stateCookie); err == nil {
		browserState = c.Value
	}
	s.setCookie(w, r, stateCookie, "", -time.Second)
	if q.Get("error") != "" {
		loginFailed(w, r, "provider_refused")
		return nil
	}
	id, err := s.OIDC.Finish(r.Context(), browserState, q.Get("state"), q.Get("code"))
	if err != nil {
		s.Log.Warn("OIDC login failed", "error", err)
		loginFailed(w, r, "login_failed")
		return nil
	}
	if id.LinkUserID != 0 {
		// The same person must still be logged in when they come back.
		if u, err := s.currentUser(r); err != nil || u.ID != id.LinkUserID {
			loginFailed(w, r, "login_failed")
			return nil
		}
		if err := s.Store.LinkIdentity(r.Context(), id.LinkUserID, id.Issuer, id.Subject); errors.Is(err, store.ErrConflict) {
			http.Redirect(w, r, "/?settings=account&error=already_linked", http.StatusSeeOther)
			return nil
		} else if err != nil {
			return err
		}
		http.Redirect(w, r, "/?settings=account", http.StatusSeeOther)
		return nil
	}
	u, err := s.Store.UserByIdentity(r.Context(), id.Issuer, id.Subject)
	if errors.Is(err, store.ErrNotFound) {
		if has, err := s.Store.HasUsers(r.Context()); err != nil {
			return err
		} else if !has || !s.OIDC.SignupAllowed(id) {
			loginFailed(w, r, "signup_refused")
			return nil
		}
		name, nameErr := cleanUsername(id.Username)
		if nameErr != nil {
			name = "reader"
		}
		u, err = s.Store.CreateUserWithIdentity(r.Context(), name, id.Issuer, id.Subject)
	}
	if err != nil {
		return err
	}
	if u.Disabled {
		loginFailed(w, r, "account_disabled")
		return nil
	}
	if err := s.startSession(w, r, u); err != nil {
		return err
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return nil
}

func (s *server) me(w http.ResponseWriter, r *http.Request, u store.User) error {
	return s.writeMe(w, r, http.StatusOK, u)
}

// writeMe answers with what only the user themselves may see.
func (s *server) writeMe(w http.ResponseWriter, r *http.Request, status int, u store.User) error {
	settings, err := s.Store.Settings(r.Context(), u.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, status, struct {
		store.User
		Settings store.Settings `json:"settings"`
	}{u, settings})
}

func (s *server) updateSettings(w http.ResponseWriter, r *http.Request, u store.User) error {
	var changes json.RawMessage
	if err := readJSON(w, r, &changes); err != nil {
		return err
	}
	settings, err := s.Store.UpdateSettings(r.Context(), u.ID, changes)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, settings)
}

func (s *server) changePassword(w http.ResponseWriter, r *http.Request, u store.User) error {
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if u.HasPassword {
		key := "password\x00" + strconv.FormatInt(u.ID, 10)
		release, err := takeSlot(r, s.logins)
		if err != nil {
			return err
		}
		defer release()
		if wait, err := s.Store.Attempt(r.Context(), key, time.Now()); err != nil {
			return err
		} else if wait > 0 {
			return &apiError{http.StatusTooManyRequests, "too_many_attempts", "Too many attempts. Try again later."}
		}
		ok, err := auth.VerifyPassword(r.Context(), u.PasswordHash, in.Current)
		if err != nil {
			return err
		}
		if !ok {
			return &apiError{http.StatusForbidden, "wrong_password", "Your current password is wrong."}
		}
		if err := s.Store.ForgetAttempts(r.Context(), key); err != nil {
			return err
		}
	}
	hash, err := s.hash(r, in.New, u.Username)
	if err != nil {
		return err
	}
	if _, err := s.Store.UpdateUser(r.Context(), u.ID, store.UserUpdate{PasswordHash: &hash, KeepSession: tokenHash(r)}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) listUsers(w http.ResponseWriter, r *http.Request, _ store.User) error {
	users, err := s.Store.Users(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *server) createUser(w http.ResponseWriter, r *http.Request, _ store.User) error {
	var in struct {
		credentials
		IsAdmin bool `json:"is_admin"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanUsername(in.Username)
	if err != nil {
		return err
	}
	hash, err := s.hash(r, in.Password, name)
	if err != nil {
		return err
	}
	u, err := s.Store.CreateUser(r.Context(), name, hash, in.IsAdmin)
	if errors.Is(err, store.ErrConflict) {
		return &apiError{http.StatusConflict, "already_exists", "That username is taken."}
	} else if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, u)
}

func (s *server) updateUser(w http.ResponseWriter, r *http.Request, me store.User) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Password *string `json:"password"`
		IsAdmin  *bool   `json:"is_admin"`
		Disabled *bool   `json:"disabled"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	up := store.UserUpdate{IsAdmin: in.IsAdmin, Disabled: in.Disabled}
	if in.Password != nil {
		if id == me.ID {
			return badRequest("Change your own password under your account, where your current one is checked.")
		}
		who, err := s.Store.User(r.Context(), id)
		if err != nil {
			return err
		}
		hash, err := s.hash(r, *in.Password, who.Username)
		if err != nil {
			return err
		}
		up.PasswordHash = &hash
	}
	u, err := s.Store.UpdateUser(r.Context(), id, up)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, u)
}

func (s *server) deleteUser(w http.ResponseWriter, r *http.Request, _ store.User) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := s.Store.DeleteUser(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) listBackups(w http.ResponseWriter, _ *http.Request, _ store.User) error {
	return s.writeBackups(w, http.StatusOK)
}

func (s *server) createBackup(w http.ResponseWriter, r *http.Request, _ store.User) error {
	http.NewResponseController(w).SetWriteDeadline(time.Time{}) // large databases take a while
	if _, err := s.Store.Backup(r.Context()); errors.Is(err, store.ErrOwnBackups) {
		return &apiError{http.StatusConflict, "own_backups", sentence(err.Error())}
	} else if err != nil {
		return err
	}
	return s.writeBackups(w, http.StatusCreated)
}

func (s *server) writeBackups(w http.ResponseWriter, status int) error {
	list, lastErr, err := s.Store.Backups()
	if err != nil {
		return err
	}
	msg := ""
	if lastErr != nil {
		msg = lastErr.Error()
	}
	return writeJSON(w, status, map[string]any{"backups": list, "last_error": msg, "managed": !s.Store.OnPostgres(),
		"every_hours": int(s.Config.BackupEvery.Hours()), "keep": s.Config.BackupKeep})
}
