package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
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
		"version": s.Version, "setup_required": !has, "password_login": s.Config.PasswordLogin, "oidc": oidc, "passkeys": s.passkeysOn(),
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
	// The name is cleaned first as the database does it. Otherwise hidden characters
	// in it would give the same account a new count.
	name := strings.TrimSpace(store.CleanText(in.Username))
	key := s.clientNetwork(r) + "\x00" + strings.ToLower(name)
	release, err := takeSlot(r, s.logins)
	if err != nil {
		return err
	}
	defer release()
	// Counted before the slow check, so parallel guesses all count.
	if err := s.guess(w, r, key, store.PasswordLimits, ""); err != nil {
		return err
	}
	u, err := s.Store.UserByName(r.Context(), name)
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
	if u.TwoFactor {
		return s.askSecond(w, r, u)
	}
	return s.finishLogin(w, r, u)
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
	token, hash := auth.NewToken()
	if err := s.Store.CreateSession(r.Context(), store.NewSession{TokenHash: hash, Replaces: tokenHash(r), UserID: u.ID, TTL: sessionTTL,
		Browser: r.UserAgent(), Address: s.clientIP(r)}); err != nil {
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

func (s *server) currentUser(r *http.Request) (store.User, store.Session, error) {
	hash := tokenHash(r)
	if hash == nil {
		return store.User{}, store.Session{}, errLoggedOut
	}
	u, session, err := s.Store.SessionUser(r.Context(), hash)
	if errors.Is(err, store.ErrNotFound) {
		return u, session, errLoggedOut
	} else if err != nil {
		return u, session, err
	}
	if time.Since(session.LastSeenAt) > time.Hour { // often enough for the list of devices
		if err := s.Store.SawSession(r.Context(), session.ID, s.clientIP(r)); err != nil {
			s.Log.Warn("could not note that a session is in use", "error", err)
		}
	}
	return u, session, nil
}

func (s *server) logout(w http.ResponseWriter, r *http.Request, _ store.User) error {
	if err := s.Store.DeleteSession(r.Context(), tokenHash(r)); err != nil {
		return err
	}
	s.setCookie(w, r, sessionCookie, "", -time.Second)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// oidcStart begins a login. With again=1 it is for someone who confirms who they
// are, so the provider shall ask them.
func (s *server) oidcStart(w http.ResponseWriter, r *http.Request) error {
	if s.OIDC == nil {
		return store.ErrNotFound
	}
	target, err := s.startOIDC(w, r, 0, r.URL.Query().Get("again") == "1")
	if errors.Is(err, errProvider) {
		loginFailed(w, r, "provider_unavailable")
		return nil
	} else if err != nil {
		return err
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
	return nil
}

var errProvider = &apiError{http.StatusBadGateway, "provider_unavailable", "The login provider cannot be reached right now. Try again in a moment."}

func (s *server) startOIDC(w http.ResponseWriter, r *http.Request, linkTo int64, ask bool) (target string, err error) {
	release, err := takeSlot(r, s.oidcStarts)
	if err != nil {
		return "", err
	}
	defer release()
	target, state, err := s.OIDC.Start(r.Context(), linkTo, ask)
	if err != nil {
		s.Log.Error("could not reach the OIDC provider", "error", err)
		return "", errProvider
	}
	s.setCookie(w, r, stateCookie, state, 10*time.Minute)
	return target, nil
}

// linkOIDC connects the provider to the account, which makes it a way to log in.
func (s *server) linkOIDC(w http.ResponseWriter, r *http.Request, u store.User) error {
	if s.OIDC == nil {
		return store.ErrNotFound
	}
	if u.OIDCLinked {
		return &apiError{http.StatusConflict, "already_connected", "Your account is connected already. Disconnect it first."}
	}
	target, err := s.startOIDC(w, r, u.ID, false)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]string{"url": target})
}

func (s *server) unlinkOIDC(w http.ResponseWriter, r *http.Request, u store.User) error {
	if !s.Config.PasswordLogin {
		return errOnlyProvider
	}
	_, err := s.Store.UpdateUser(r.Context(), u.ID, store.UserUpdate{NoProvider: true, KeepSession: tokenHash(r)})
	if errors.Is(err, store.ErrNoPassword) {
		return &apiError{http.StatusConflict, "no_password", "Set a password first, under Settings > Security. Otherwise you could not log in any more."}
	}
	return done(w, err)
}

// errOnlyProvider keeps people from being locked out.
var errOnlyProvider = &apiError{http.StatusConflict, "password_login_off", "Password login is turned off on this server, so the login provider is the only way in."}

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
		if u, _, err := s.currentUser(r); err != nil || u.ID != id.LinkUserID {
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
	next := "/"
	if before, _, err := s.currentUser(r); err == nil && before.ID == u.ID {
		next = "/?settings=security" // they came from there to confirm who they are
	}
	if err := s.startSession(w, r, u); err != nil {
		return err
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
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

// changePassword does not ask for the current one, because the route wants a
// login from the last minutes. That also works for people who have none yet.
func (s *server) changePassword(w http.ResponseWriter, r *http.Request, u store.User) error {
	var in struct {
		New string `json:"new_password"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	hash, err := s.hash(r, in.New, u.Username)
	if err != nil {
		return err
	}
	_, err = s.Store.UpdateUser(r.Context(), u.ID, store.UserUpdate{PasswordHash: &hash, KeepSession: tokenHash(r)})
	return done(w, err)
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
		// TwoFactor can only be turned off, for someone who lost their phone.
		TwoFactor *bool `json:"two_factor"`
		// OIDCLinked can only be turned off as well, for someone whose account was broken into.
		OIDCLinked *bool `json:"oidc_linked"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	up := store.UserUpdate{IsAdmin: in.IsAdmin, Disabled: in.Disabled}
	if in.TwoFactor != nil {
		if *in.TwoFactor || id == me.ID {
			return badRequest("Everyone turns two-factor login on for themselves. Change your own under Settings > Security.")
		}
		up.NoTwoFactor = true
	}
	if in.OIDCLinked != nil {
		if *in.OIDCLinked || id == me.ID {
			return badRequest("Everyone connects a login provider for themselves. Change your own under Settings > Account.")
		}
		if !s.Config.PasswordLogin {
			return errOnlyProvider
		}
		up.NoProvider = true
	}
	if in.Password != nil {
		if id == me.ID {
			return badRequest("Change your own password under Settings > Security.")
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
	if errors.Is(err, store.ErrNoPassword) {
		return &apiError{http.StatusConflict, "no_password", "Set a password for this account first. Otherwise nobody could log in to it any more."}
	} else if err != nil {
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
