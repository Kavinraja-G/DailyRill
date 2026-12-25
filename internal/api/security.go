package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/auth"
	"github.com/Kavinraja-G/DailyRill/internal/store"
	"rsc.io/qr"
)

const (
	secondCookie  = "dailyrill_second"  // the password was right, the second step is missing
	passkeyCookie = "dailyrill_passkey" // a login with a passkey was started
	stepTTL       = 5 * time.Minute
	setupTTL      = 15 * time.Minute // finding and installing an app takes a while
	// recentLogin is how long after a login someone may change what protects the account.
	recentLogin = 10 * time.Minute

	pendingSecond       = "second"
	pendingPasskeyLogin = "passkey-login"
	pendingPasskeyAdd   = "passkey-add"
	pendingApp          = "app"
)

var (
	errConfirm         = &apiError{http.StatusForbidden, "confirm_needed", "Log in again to confirm that it is you."}
	errLoginExpired    = &apiError{http.StatusUnauthorized, "login_expired", "That took too long. Start again with your password."}
	errWrongCode       = &apiError{http.StatusUnauthorized, "wrong_code", "This code is wrong or was used before. Wait for the next one, and check that the time on your phone is right."}
	errWrongRecovery   = &apiError{http.StatusUnauthorized, "wrong_code", "This recovery code is wrong or was used before."}
	errPasskeyFailed   = &apiError{http.StatusUnauthorized, "passkey_failed", "This passkey does not work here."}
	errNoPasskeys      = &apiError{http.StatusConflict, "passkeys_unavailable", "Passkeys need HTTPS, and DAILYRILL_BASE_URL set to the address of this server."}
	errNoKey           = &apiError{http.StatusConflict, "no_secret_key", "Authenticator apps need DAILYRILL_SECRET_KEY on this server."}
	errCodesNotChecked = &apiError{http.StatusServiceUnavailable, "codes_unavailable", "The server cannot check codes from apps right now, because its secret key is missing or wrong. Use a recovery code or a passkey."}
)

// guess counts one guess and refuses it if there were too many.
func (s *server) guess(w http.ResponseWriter, r *http.Request, key string, limits store.Limits, hint string) error {
	wait, err := s.Store.Attempt(r.Context(), key, limits, time.Now())
	if err != nil || wait <= 0 {
		return err
	}
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	return &apiError{http.StatusTooManyRequests, "too_many_attempts", "Too many attempts. " + hint + "Try again in " + inWords(wait) + "."}
}

func inWords(d time.Duration) string {
	for _, u := range []struct {
		size time.Duration
		name string
	}{{time.Hour, "hour"}, {time.Minute, "minute"}, {time.Second, "second"}} {
		if n := int(math.Ceil(float64(d) / float64(u.size))); n > 1 || u.size == time.Second {
			if n == 1 {
				return "1 " + u.name
			}
			return fmt.Sprintf("%d %ss", n, u.name)
		}
	}
	return ""
}

// stepCookie is sent only to the routes that finish a login.
func (s *server) stepCookie(w http.ResponseWriter, r *http.Request, name, value string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/api/v1/session", MaxAge: int(ttl.Seconds()),
		HttpOnly: true, Secure: s.isHTTPS(r), SameSite: http.SameSiteStrictMode})
}

func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

// startStep remembers something under a new token, which the browser gets as a cookie.
func (s *server) startStep(w http.ResponseWriter, r *http.Request, cookie, kind string, userID int64, data string) error {
	token, _, err := auth.NewToken()
	if err != nil {
		return err
	}
	now := time.Now()
	if err := s.Store.SavePending(r.Context(), token, auth.Pending{Kind: kind, UserID: userID, Data: data, Expires: now.Add(stepTTL)}, now); err != nil {
		return err
	}
	s.stepCookie(w, r, cookie, token, stepTTL)
	return nil
}

// askSecond answers a right password if the account wants more than that.
func (s *server) askSecond(w http.ResponseWriter, r *http.Request, u store.User) error {
	f, err := s.Store.SecondFactor(r.Context(), u.ID)
	if err != nil {
		return err
	}
	if err := s.startStep(w, r, secondCookie, pendingSecond, u.ID, ""); err != nil {
		return err
	}
	return writeJSON(w, http.StatusAccepted, map[string]any{"second_step": map[string]bool{"app": f.App, "passkey": len(f.Passkeys) > 0 && s.passkeysOn()}})
}

func secondKey(userID int64) string { return "second\x00" + strconv.FormatInt(userID, 10) }

func (s *server) secondStep(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code         string `json:"code"`
		RecoveryCode string `json:"recovery_code"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	token := cookieValue(r, secondCookie)
	p, err := s.Store.Pending(r.Context(), pendingSecond, token, time.Now())
	if errors.Is(err, store.ErrNotFound) {
		return errLoginExpired
	} else if err != nil {
		return err
	}
	u, err := s.Store.User(r.Context(), p.UserID)
	if errors.Is(err, store.ErrNotFound) || u.Disabled {
		return errLoginExpired
	} else if err != nil {
		return err
	}
	release, err := takeSlot(r, s.logins)
	if err != nil {
		return err
	}
	defer release()
	// Counted for the account and not for the address: whoever is here knows the
	// password, and can have many addresses. Recovery codes cannot be guessed. They
	// have their own count, so that an attacker cannot block the owner's way in.
	key, limits, hint, wrong := secondKey(u.ID), store.SecondStepLimits, "A recovery code still works. ", errWrongCode
	if in.RecoveryCode != "" {
		key, limits, hint, wrong = "recovery\x00"+s.clientIP(r)+"\x00"+strconv.FormatInt(u.ID, 10), store.PasswordLimits, "", errWrongRecovery
	}
	if err := s.guess(w, r, key, limits, hint); err != nil {
		return err
	}
	if in.RecoveryCode != "" {
		err = s.Store.UseRecoveryCode(r.Context(), u.ID, auth.HashRecoveryCode(in.RecoveryCode))
	} else {
		err = s.useAppCode(r, u, in.Code)
	}
	if errors.Is(err, store.ErrNotFound) {
		s.Log.Warn("wrong second step after the right password", "username", u.Username, "address", s.clientIP(r))
		return wrong
	} else if err != nil {
		return err
	}
	if err := errors.Join(s.Store.ForgetAttempts(r.Context(), key), s.Store.ForgetAttempts(r.Context(), secondKey(u.ID))); err != nil {
		return err
	}
	if _, err := s.Store.TakePending(r.Context(), pendingSecond, token, time.Now()); err != nil {
		return errLoginExpired // finished by another request, or stopped meanwhile
	}
	return s.finishLogin(w, r, u)
}

func (s *server) finishLogin(w http.ResponseWriter, r *http.Request, u store.User) error {
	for _, name := range []string{secondCookie, passkeyCookie} {
		if cookieValue(r, name) != "" {
			s.stepCookie(w, r, name, "", -time.Second)
		}
	}
	if err := s.startSession(w, r, u); err != nil {
		return err
	}
	return s.writeMe(w, r, http.StatusOK, u)
}

// useAppCode returns ErrNotFound for a wrong or used code.
func (s *server) useAppCode(r *http.Request, u store.User, code string) error {
	locked, err := s.Store.AppSecret(r.Context(), u.ID)
	if err != nil {
		return err
	}
	if s.Key == nil {
		return errCodesNotChecked
	}
	secret, err := s.Key.UnlockApp(locked, u.ID)
	if err != nil {
		s.Log.Error("cannot check a code", "username", u.Username, "error", err)
		return errCodesNotChecked
	}
	step, ok := auth.CheckAppCode(secret, code, time.Now())
	if !ok {
		return store.ErrNotFound
	}
	return s.Store.UseAppStep(r.Context(), u.ID, step)
}

// passkeysOn: if only OIDC may be used, passkeys would be a way around it.
func (s *server) passkeysOn() bool { return s.Passkeys != nil && s.Config.PasswordLogin }

func (s *server) startPasskeyLogin(w http.ResponseWriter, r *http.Request) error {
	if !s.passkeysOn() {
		return errNoPasskeys
	}
	release, err := takeSlot(r, s.logins)
	if err != nil {
		return err
	}
	defer release()
	options, state, err := s.Passkeys.StartLogin()
	if err != nil {
		return err
	}
	if err := s.startStep(w, r, passkeyCookie, pendingPasskeyLogin, 0, state); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, options)
}

// passkeyLogin is a whole login: the device has checked the person already.
func (s *server) passkeyLogin(w http.ResponseWriter, r *http.Request) error {
	if !s.passkeysOn() {
		return errNoPasskeys
	}
	var response json.RawMessage
	if err := readJSON(w, r, &response); err != nil {
		return err
	}
	// Taken before any check, so that a challenge cannot be tried twice.
	p, err := s.Store.TakePending(r.Context(), pendingPasskeyLogin, cookieValue(r, passkeyCookie), time.Now())
	if errors.Is(err, store.ErrNotFound) {
		return &apiError{http.StatusUnauthorized, "login_expired", "That took too long. Try again."}
	} else if err != nil {
		return err
	}
	var u store.User
	var used store.Passkey
	var findErr error
	credential, err := s.Passkeys.FinishLogin(p.Data, response, func(id []byte) (auth.PasskeyUser, error) {
		var handle []byte
		u, handle, used, findErr = s.Store.PasskeyOwner(r.Context(), id)
		return auth.PasskeyUser{Handle: handle, Name: u.Username, Credentials: []string{used.Credential}}, findErr
	})
	if findErr != nil && !errors.Is(findErr, store.ErrNotFound) {
		return findErr
	} else if errors.Is(err, auth.ErrPasskey) {
		s.Log.Warn("login with a passkey failed", "username", u.Username, "address", s.clientIP(r), "error", err)
		return errPasskeyFailed
	} else if err != nil {
		return err
	}
	if u.Disabled {
		return errPasskeyFailed
	}
	if err := s.Store.UsePasskey(r.Context(), used, credential); errors.Is(err, store.ErrNotFound) {
		return errPasskeyFailed // used by another login at the same moment, or removed
	} else if err != nil {
		return err
	}
	if err := s.Store.ForgetAttempts(r.Context(), secondKey(u.ID)); err != nil {
		return err
	}
	return s.finishLogin(w, r, u)
}

func (s *server) security(w http.ResponseWriter, r *http.Request, u store.User) error {
	f, err := s.Store.SecondFactor(r.Context(), u.ID)
	if err != nil {
		return err
	}
	_, current, err := s.Store.SessionUser(r.Context(), tokenHash(r))
	if err != nil {
		return err
	}
	sessions, err := s.Store.Sessions(r.Context(), u.ID)
	if err != nil {
		return err
	}
	for i := range sessions {
		sessions[i].Current = sessions[i].ID == current.ID
	}
	return writeJSON(w, http.StatusOK, struct {
		store.SecondFactor
		AppAvailable      bool            `json:"app_available"`
		PasskeysAvailable bool            `json:"passkeys_available"`
		Sessions          []store.Session `json:"sessions"`
	}{f, s.Key != nil, s.passkeysOn(), sessions})
}

// startApp makes a secret, which counts only after the first code from the app.
func (s *server) startApp(w http.ResponseWriter, r *http.Request, u store.User) error {
	if s.Key == nil {
		return errNoKey
	}
	secret, now := auth.NewAppSecret(), time.Now()
	if err := s.Store.SavePending(r.Context(), strconv.FormatInt(u.ID, 10), auth.Pending{Kind: pendingApp, UserID: u.ID,
		Data: s.Key.LockApp(secret, u.ID), Expires: now.Add(setupTTL)}, now); err != nil {
		return err
	}
	account := u.Username
	if s.Config.BaseURL != nil {
		account += "@" + s.Config.BaseURL.Host
	}
	address := auth.AppURL(secret, "DailyRill", account)
	picture, err := qrPicture(address)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]string{"secret": auth.AppSecretText(secret), "url": address, "qr": picture})
}

// qrPicture returns a QR code as the address of an image. It is drawn here,
// because the secret in it must not go to anyone else.
func qrPicture(text string) (string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	const margin = 4 // scanners need it
	var path strings.Builder
	for y := range code.Size {
		for x := range code.Size {
			if code.Black(x, y) {
				fmt.Fprintf(&path, "M%d %dh1v1h-1z", x+margin, y+margin)
			}
		}
	}
	size := code.Size + 2*margin
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges"><path fill="#fff" d="M0 0h%[1]dv%[1]dH0z"/><path d="%[3]s"/></svg>`, size, size, path.String())
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg)), nil
}

func (s *server) confirmApp(w http.ResponseWriter, r *http.Request, u store.User) error {
	var in struct {
		Code string `json:"code"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if s.Key == nil {
		return errNoKey
	}
	token := strconv.FormatInt(u.ID, 10)
	p, err := s.Store.Pending(r.Context(), pendingApp, token, time.Now())
	if errors.Is(err, store.ErrNotFound) {
		return &apiError{http.StatusConflict, "setup_expired", "That took too long. Start again."}
	} else if err != nil {
		return err
	}
	secret, err := s.Key.UnlockApp(p.Data, u.ID)
	if err != nil {
		return err
	}
	step, ok := auth.CheckAppCode(secret, in.Code, time.Now())
	if !ok {
		return &apiError{http.StatusBadRequest, "wrong_code", "This code is wrong. Wait for the next one, and check that the time on your phone is right."}
	}
	codes, hashes := auth.NewRecoveryCodes()
	first, err := s.Store.AddApp(r.Context(), u.ID, p.Data, step, hashes, tokenHash(r))
	if err != nil {
		return err
	}
	if _, err := s.Store.TakePending(r.Context(), pendingApp, token, time.Now()); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return writeCodes(w, first, codes)
}

// writeCodes shows the recovery codes the one time that is possible.
func writeCodes(w http.ResponseWriter, inUse bool, codes []string) error {
	if !inUse {
		codes = []string{}
	}
	return writeJSON(w, http.StatusOK, map[string][]string{"recovery_codes": codes})
}

func (s *server) removeApp(w http.ResponseWriter, r *http.Request, u store.User) error {
	return done(w, s.Store.RemoveApp(r.Context(), u.ID, tokenHash(r)))
}

func done(w http.ResponseWriter, err error) error {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}

func (s *server) newRecoveryCodes(w http.ResponseWriter, r *http.Request, u store.User) error {
	codes, hashes := auth.NewRecoveryCodes()
	if err := s.Store.ReplaceRecoveryCodes(r.Context(), u.ID, hashes); err != nil {
		return err
	}
	return writeCodes(w, true, codes)
}

func (s *server) passkeyUser(r *http.Request, u store.User) (auth.PasskeyUser, error) {
	handle, err := s.Store.PasskeyHandle(r.Context(), u.ID)
	if err != nil {
		return auth.PasskeyUser{}, err
	}
	f, err := s.Store.SecondFactor(r.Context(), u.ID)
	who := auth.PasskeyUser{Handle: handle, Name: u.Username}
	for _, p := range f.Passkeys {
		who.Credentials = append(who.Credentials, p.Credential)
	}
	return who, err
}

func (s *server) startPasskey(w http.ResponseWriter, r *http.Request, u store.User) error {
	if !s.passkeysOn() {
		return errNoPasskeys
	}
	who, err := s.passkeyUser(r, u)
	if err != nil {
		return err
	}
	options, state, err := s.Passkeys.StartAdd(who)
	if err != nil {
		return err
	}
	now := time.Now()
	if err := s.Store.SavePending(r.Context(), strconv.FormatInt(u.ID, 10), auth.Pending{Kind: pendingPasskeyAdd, UserID: u.ID, Data: state, Expires: now.Add(stepTTL)}, now); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, options)
}

func (s *server) addPasskey(w http.ResponseWriter, r *http.Request, u store.User) error {
	var in struct {
		Name       string          `json:"name"`
		Credential json.RawMessage `json:"credential"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !s.passkeysOn() {
		return errNoPasskeys
	}
	if in.Name = strings.TrimSpace(in.Name); in.Name == "" || len(in.Name) > 200 {
		return badRequest("Give the passkey a name, so that you recognise it later.")
	}
	p, err := s.Store.TakePending(r.Context(), pendingPasskeyAdd, strconv.FormatInt(u.ID, 10), time.Now())
	if errors.Is(err, store.ErrNotFound) {
		return &apiError{http.StatusConflict, "setup_expired", "That took too long. Start again."}
	} else if err != nil {
		return err
	}
	who, err := s.passkeyUser(r, u)
	if err != nil {
		return err
	}
	id, credential, err := s.Passkeys.FinishAdd(who, p.Data, in.Credential)
	if errors.Is(err, auth.ErrPasskey) {
		s.Log.Warn("could not add a passkey", "username", u.Username, "error", err)
		return &apiError{http.StatusBadRequest, "passkey_failed", "This passkey cannot be used here."}
	} else if err != nil {
		return err
	}
	codes, hashes := auth.NewRecoveryCodes()
	first, err := s.Store.AddPasskey(r.Context(), u.ID, store.Passkey{Name: in.Name, CredentialID: id, Credential: credential}, hashes, tokenHash(r))
	if errors.Is(err, store.ErrTooManyPasskeys) {
		return &apiError{http.StatusConflict, "too_many_passkeys", sentence(err.Error())}
	} else if err != nil {
		return err
	}
	return writeCodes(w, first, codes)
}

func (s *server) removePasskey(w http.ResponseWriter, r *http.Request, u store.User) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	return done(w, s.Store.RemovePasskey(r.Context(), u.ID, id, tokenHash(r)))
}

func (s *server) endSession(w http.ResponseWriter, r *http.Request, u store.User) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	return done(w, s.Store.EndSession(r.Context(), u.ID, id))
}

func (s *server) endOtherSessions(w http.ResponseWriter, r *http.Request, u store.User) error {
	return done(w, s.Store.EndOtherSessions(r.Context(), u.ID, tokenHash(r)))
}
