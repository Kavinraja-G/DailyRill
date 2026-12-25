package api

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/auth"
	"github.com/Kavinraja-G/DailyRill/internal/config"
	"github.com/Kavinraja-G/DailyRill/internal/store"
)

func testSecretKey(t *testing.T, text string) *auth.SecretKey {
	t.Helper()
	key, err := auth.NewSecretKey(strings.Repeat(text, 40))
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func secure(t *testing.T) func(*Deps) {
	return func(d *Deps) {
		d.Key = testSecretKey(t, "k")
		d.Config.BaseURL = &url.URL{Scheme: "https", Host: "rss.test"}
		var err error
		if d.Passkeys, err = auth.NewPasskeys(d.Config.BaseURL); err != nil || d.Passkeys == nil {
			t.Fatal(err)
		}
	}
}

// client is a browser that keeps its cookies.
type client struct {
	t      *testing.T
	h      http.Handler
	jar    *cookiejar.Jar
	remote string
}

func (e *env) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{e.t, e.h, jar, "192.0.2.1:1"}
}

func (c *client) send(method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://rss.test/api/v1"+path, strings.NewReader(body))
	for _, k := range c.jar.Cookies(r.URL) {
		r.AddCookie(k)
	}
	r.RemoteAddr = c.remote
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	c.jar.SetCookies(r.URL, w.Result().Cookies())
	return w
}

// call expects a status, and for errors their code.
func (c *client) call(method, path, body string, want int, code ...string) string {
	c.t.Helper()
	w := c.send(method, path, body)
	if w.Code != want || len(code) > 0 && !strings.Contains(w.Body.String(), `"code":"`+code[0]+`"`) {
		c.t.Fatalf("%s %s %s: %d %s, want %d %v", method, path, body, w.Code, w.Body, want, code)
	}
	return w.Body.String()
}

func (c *client) login(name string, want int) string {
	c.t.Helper()
	return c.call("POST", "/session", strings.Replace(login, "root", name, 1), want)
}

type recovery struct {
	Codes []string `json:"recovery_codes"`
}

// withApp turns the app on and returns its secret, the recovery codes, and the
// step of the code that was used.
func (c *client) withApp() (secret []byte, codes []string, step int64) {
	c.t.Helper()
	app := decode[struct{ Secret, URL, QR string }](c.t, c.call("POST", "/me/app", "", 200))
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(app.Secret)
	if err != nil || !strings.Contains(app.URL, "secret="+app.Secret) || !strings.HasPrefix(app.QR, "data:image/svg+xml;base64,") {
		c.t.Fatal(app, err)
	}
	step = auth.AppStep(time.Now())
	codes = decode[recovery](c.t, c.call("POST", "/me/app/confirm", codeBody(secret, step), 200)).Codes
	if len(codes) != 10 {
		c.t.Fatal(codes)
	}
	return secret, codes, step
}

func codeBody(secret []byte, step int64) string {
	return fmt.Sprintf(`{"code":%q}`, auth.AppCode(secret, step))
}

func recoveryBody(code string) string { return fmt.Sprintf(`{"recovery_code":%q}`, code) }

const secondStepPath = "/session/second-step"

func TestLoginWithApp(t *testing.T) {
	t.Parallel()
	e := newEnv(t, secure(t))
	e.user("root", true)
	root, elsewhere := e.client(), e.client()
	root.login("root", 200)
	elsewhere.login("root", 200)

	// A code of the app proves that it was set up right.
	root.call("POST", "/me/app/confirm", `{"code":"000000"}`, 409, "setup_expired")
	root.call("POST", "/me/app", "", 200)
	root.call("POST", "/me/app/confirm", `{"code":"12345"}`, 400, "wrong_code")
	if me := root.call("GET", "/me", "", 200); !strings.Contains(me, `"two_factor":false`) {
		t.Error("on without a code:", me)
	}
	secret, codes, step := root.withApp()
	elsewhere.call("GET", "/me", "", 401)
	if me := root.call("GET", "/me", "", 200); !strings.Contains(me, `"two_factor":true`) {
		t.Error(me)
	}

	// The password alone gives a cookie for the second step and nothing else.
	c := e.client()
	w := c.send("POST", "/session", login)
	k := w.Result().Cookies()
	if w.Code != 202 || strings.TrimSpace(w.Body.String()) != `{"second_step":{"app":true,"passkey":false}}` || len(k) != 1 ||
		!k[0].HttpOnly || !k[0].Secure || k[0].SameSite != http.SameSiteStrictMode || k[0].Path != "/api/v1/session" || k[0].MaxAge != 300 {
		t.Fatal(w.Code, w.Body, k)
	}
	c.call("GET", "/me", "", 401)
	e.client().call("POST", secondStepPath, codeBody(secret, step+1), 401, "login_expired") // no password
	c.call("POST", secondStepPath, codeBody(secret, step), 401, "wrong_code")               // used for the setup
	c.call("POST", secondStepPath, `{}`, 401, "wrong_code")

	// One code opens one session, also when two servers get it at the same moment.
	second := *c
	second.h = New(e.d)
	var wg sync.WaitGroup
	var opened atomic.Int32
	for i := range 20 {
		wg.Go(func() {
			from := []*client{c, &second}[i%2]
			w := from.send("POST", secondStepPath, codeBody(secret, step+1))
			if w.Code == 200 {
				opened.Add(1)
			} else if w.Code != 401 && w.Code != 429 {
				t.Error(w.Code, w.Body)
			}
		})
	}
	wg.Wait()
	if opened.Load() != 1 {
		t.Fatalf("one code opened %d sessions", opened.Load())
	}
	c.call("GET", "/me", "", 200)

	// Guessing gets slow, but the owner can still get in.
	guesser := e.client()
	guesser.login("root", 202)
	for range 5 {
		guesser.send("POST", secondStepPath, `{"code":"000000"}`)
	}
	w = guesser.send("POST", secondStepPath, `{"code":"000000"}`)
	if n, _ := strconv.Atoi(w.Header().Get("Retry-After")); w.Code != 429 || n < 25 || n > 30 || !strings.Contains(w.Body.String(), "recovery code still works") {
		t.Error(w.Code, w.Header(), w.Body)
	}
	owner := e.client()
	owner.remote = "198.51.100.7:1" // the count is for the account, wherever guesses come from
	owner.login("root", 202)
	owner.call("POST", secondStepPath, codeBody(secret, step+1), 429)
	owner.call("POST", secondStepPath, recoveryBody("aaaa-aaaa-aaaa-aaaa"), 401, "wrong_code")
	halfWay := owner.jar.Cookies(&url.URL{Scheme: "https", Host: "rss.test", Path: "/api/v1/session"})
	owner.call("POST", secondStepPath, recoveryBody(strings.ToUpper(codes[0])), 200)
	if w := e.serve(req{method: "POST", path: secondStepPath, body: recoveryBody(codes[1]), cookies: halfWay}); w.Code != 401 || !strings.Contains(w.Body.String(), "login_expired") {
		t.Error("the password counts for more than one login:", w.Code, w.Body)
	}
	again := e.client()
	again.login("root", 202)
	again.call("POST", secondStepPath, recoveryBody(codes[0]), 401, "wrong_code")
	again.call("POST", secondStepPath, `{"code":"000000"}`, 401, "wrong_code") // the count started anew
	if s := owner.call("GET", "/me/security", "", 200); !strings.Contains(s, `"recovery_codes":9`) {
		t.Error(s)
	}

	// New codes replace the old ones.
	fresh := decode[recovery](t, owner.call("POST", "/me/recovery-codes", "", 200)).Codes
	again.call("POST", secondStepPath, recoveryBody(codes[1]), 401, "wrong_code")

	// A new password stops whoever is half-way with the old one.
	owner.call("PUT", "/me/password", `{"new_password":"long enough password"}`, 204)
	again.call("POST", secondStepPath, recoveryBody(fresh[0]), 401, "login_expired")

	// Without the right key, codes cannot be checked. Recovery codes can.
	for name, key := range map[string]*auth.SecretKey{"none": nil, "another": testSecretKey(t, "x")} {
		d := e.d
		d.Key = key
		lost := e.client()
		lost.h = New(d)
		lost.login("root", 202)
		lost.call("POST", secondStepPath, codeBody(secret, step+1), 503, "codes_unavailable")
		lost.call("POST", secondStepPath, recoveryBody(map[string]string{"none": fresh[1], "another": fresh[2]}[name]), 200)
		if name == "none" {
			lost.call("POST", "/me/app", "", 409, "no_secret_key")
		}
	}

	owner.call("DELETE", "/me/app", "", 204)
	if s := owner.call("GET", "/me/security", "", 200); !strings.Contains(s, `"recovery_codes":0`) {
		t.Error("codes are left:", s)
	}
	e.client().login("root", 200)
}

func TestAdminHelpsWithLostPhone(t *testing.T) {
	t.Parallel()
	e := newEnv(t, secure(t))
	root, _ := e.user("root", true)
	bob, _ := e.user("bob", false)
	admin, phone := e.client(), e.client()
	admin.login("root", 200)
	phone.login("bob", 200)
	phone.withApp()
	path := fmt.Sprintf("/users/%d", bob.ID)
	if list := admin.call("GET", "/users", "", 200); !strings.Contains(list, `"two_factor":true`) {
		t.Error(list)
	}
	admin.call("PATCH", path, `{"two_factor":true}`, 400)
	admin.call("PATCH", fmt.Sprintf("/users/%d", root.ID), `{"two_factor":false}`, 400)
	if u := admin.call("PATCH", path, `{"two_factor":false}`, 200); !strings.Contains(u, `"two_factor":false`) {
		t.Error(u)
	}
	phone.call("GET", "/me", "", 401)
	phone.login("bob", 200)
}

// The secret of an app must not be readable anywhere but in the answer that shows it.
func TestAppSecretStaysHidden(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var log bytes.Buffer
	e := newEnv(t, secure(t), func(d *Deps) {
		d.Store, d.Log = st, slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	e.user("root", true)
	c := e.client()
	c.login("root", 200)
	secret, codes, step := c.withApp()
	found := c.call("GET", "/me/security", "", 200) + c.call("GET", "/me", "", 200) + c.call("GET", "/users", "", 200) + c.call("GET", "/me/data", "", 200)
	c.call("POST", "/admin/backups", "", 201)
	other := e.client()
	other.login("root", 202)
	other.call("POST", secondStepPath, codeBody(secret, step), 401)
	other.call("POST", secondStepPath, codeBody(secret, step+1), 200)
	found += log.String()
	files := 0
	e.check(filepath.WalkDir(dir, func(path string, f os.DirEntry, err error) error {
		if err == nil && !f.IsDir() {
			files++
			data, err := os.ReadFile(path)
			found += string(data)
			return err
		}
		return err
	}))
	if files < 2 || !strings.Contains(found, "root") {
		t.Fatalf("looked at %d files", files)
	}
	for name, s := range map[string]string{
		"raw": string(secret), "base32": auth.AppSecretText(secret), "base64": base64.RawStdEncoding.EncodeToString(secret), "hex": fmt.Sprintf("%x", secret),
		"code": auth.AppCode(secret, step+1), "recovery code": codes[0], "recovery code without dashes": strings.ReplaceAll(codes[0], "-", ""),
	} {
		if strings.Contains(strings.ToLower(found), strings.ToLower(s)) {
			t.Errorf("%s can be read", name)
		}
	}
}

// device makes and uses passkeys, and can do it wrong.
type device struct {
	key          *ecdsa.PrivateKey
	id, handle   []byte
	counter      uint32
	origin, rpID string
	flags        byte
}

const (
	present  = 0x01
	verified = 0x04
	attested = 0x40
)

func newDevice() *device {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	id := make([]byte, 16)
	rand.Read(id)
	return &device{key: key, id: id, origin: "https://rss.test", rpID: "rss.test", flags: present | verified}
}

func (d device) but(change func(*device)) *device { change(&d); return &d }

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (d *device) data(kind string, flags byte, options string) (client, authenticator []byte, user string) {
	var o struct {
		PublicKey struct {
			Challenge string
			User      struct{ ID string }
		}
	}
	json.Unmarshal([]byte(options), &o)
	client, _ = json.Marshal(map[string]any{"type": kind, "challenge": o.PublicKey.Challenge, "origin": d.origin, "crossOrigin": false})
	rp := sha256.Sum256([]byte(d.rpID))
	authenticator = binary.BigEndian.AppendUint32(append(rp[:], flags), d.counter)
	return client, authenticator, o.PublicKey.User.ID
}

func (d *device) answer(response map[string]any) string {
	b, _ := json.Marshal(map[string]any{"id": b64url(d.id), "rawId": b64url(d.id), "type": "public-key", "response": response,
		"clientExtensionResults": map[string]any{"credProps": map[string]any{"rk": true}}}) // some browsers send this unasked
	return string(b)
}

// create answers the options for a new passkey.
func (d *device) create(options string) string {
	client, data, user := d.data("webauthn.create", d.flags|attested, options)
	d.handle, _ = base64.RawURLEncoding.DecodeString(user)
	data = append(data, make([]byte, 16)...) // no model
	data = append(binary.BigEndian.AppendUint16(data, uint16(len(d.id))), d.id...)
	point, _ := d.key.PublicKey.Bytes()
	data = append(data, 0xA5, 1, 2, 3, 0x26, 0x20, 1, 0x21, 0x58, 32)
	data = append(append(append(data, point[1:33]...), 0x22, 0x58, 32), point[33:]...)
	object := append([]byte("\xA3\x63fmt\x64none\x67attStmt\xA0\x68authData\x58"), byte(len(data)))
	return d.answer(map[string]any{"clientDataJSON": b64url(client), "attestationObject": b64url(append(object, data...))})
}

// get answers the options for a login.
func (d *device) get(options string) string {
	client, data, _ := d.data("webauthn.get", d.flags, options)
	hash := sha256.Sum256(client)
	digest := sha256.Sum256(append(bytes.Clone(data), hash[:]...))
	sig, _ := ecdsa.SignASN1(rand.Reader, d.key, digest[:])
	return d.answer(map[string]any{"clientDataJSON": b64url(client), "authenticatorData": b64url(data), "signature": b64url(sig), "userHandle": b64url(d.handle)})
}

func (c *client) add(d *device, name string) []string {
	c.t.Helper()
	return decode[recovery](c.t, c.call("POST", "/me/passkeys", passkeyBody(name, d.create(c.call("POST", "/me/passkeys/start", "", 200))), 200)).Codes
}

func passkeyBody(name, credential string) string {
	return fmt.Sprintf(`{"name":%q,"credential":%s}`, name, credential)
}

func (c *client) challenge() string {
	c.t.Helper()
	return c.call("POST", "/session/passkey/start", "", 200)
}

func TestPasskeys(t *testing.T) {
	t.Parallel()
	e := newEnv(t, secure(t))
	e.user("root", true)
	bobUser, _ := e.user("bob", false)
	root, bob, elsewhere := e.client(), e.client(), e.client()
	root.login("root", 200)
	bob.login("bob", 200)
	elsewhere.login("root", 200)
	const finish = "/session/passkey"

	// Adding.
	phone := newDevice()
	for name, bad := range map[string]*device{
		"a fake address":    phone.but(func(d *device) { d.origin = "https://rss.test.evil.example" }),
		"another website":   phone.but(func(d *device) { d.rpID = "evil.example" }),
		"nobody verified":   phone.but(func(d *device) { d.flags = present }),
		"nobody was there":  phone.but(func(d *device) { d.flags = verified }),
		"plain HTTP":        phone.but(func(d *device) { d.origin = "http://rss.test" }),
		"a subdomain of it": phone.but(func(d *device) { d.origin = "https://x.rss.test" }),
	} {
		if w := root.send("POST", "/me/passkeys", passkeyBody("x", bad.create(root.call("POST", "/me/passkeys/start", "", 200)))); w.Code != 400 {
			t.Errorf("added from %s: %d %s", name, w.Code, w.Body)
		}
	}
	options := root.call("POST", "/me/passkeys/start", "", 200)
	for _, want := range []string{`"residentKey":"required"`, `"userVerification":"required"`, `"id":"rss.test"`} {
		if !strings.Contains(options, want) {
			t.Errorf("no %s in %s", want, options)
		}
	}
	made := phone.create(options)
	root.call("POST", "/me/passkeys", passkeyBody(" ", made), 400, "bad_request")
	bob.call("POST", "/me/passkeys", passkeyBody("mine", made), 409, "setup_expired")
	bob.call("POST", "/me/passkeys/start", "", 200)
	bob.call("POST", "/me/passkeys", passkeyBody("mine", made), 400, "passkey_failed") // a challenge of someone else
	if codes := decode[recovery](t, root.call("POST", "/me/passkeys", passkeyBody("Phone", made), 200)).Codes; len(codes) != 10 {
		t.Error("the first passkey came with", codes)
	}
	root.call("POST", "/me/passkeys", passkeyBody("Phone", made), 409, "setup_expired")
	elsewhere.call("GET", "/me", "", 401)
	key := newDevice()
	key.counter = 5
	if codes := root.add(key, "Key"); len(codes) != 0 {
		t.Error("the second passkey replaced the recovery codes")
	}
	if options := root.call("POST", "/me/passkeys/start", "", 200); !strings.Contains(options, b64url(phone.id)) {
		t.Error("the browser is not told which passkeys are there already")
	}

	// Logging in, also where a password alone is not enough.
	c := e.client()
	c.call("POST", finish, phone.get(c.challenge()), 200)
	if me := c.call("GET", "/me", "", 200); !strings.Contains(me, `"username":"root"`) {
		t.Error(me)
	}
	c = e.client()
	if body := c.login("root", 202); !strings.Contains(body, `{"app":false,"passkey":true}`) {
		t.Error(body)
	}
	w := c.send("POST", finish, phone.get(c.challenge()))
	if w.Code != 200 || len(w.Result().Cookies()) != 3 { // the session, and the two of the login end
		t.Error(w.Code, w.Body, w.Result().Cookies())
	}

	refused := func(what string, c *client, answer string, code string) {
		t.Helper()
		if w := c.send("POST", finish, answer); w.Code != 401 || !strings.Contains(w.Body.String(), code) {
			t.Errorf("%s: %d %s", what, w.Code, w.Body)
		}
		if w := c.send("GET", "/me", ""); w.Code != 401 {
			t.Errorf("%s: logged in", what)
		}
	}
	stranger := newDevice()
	for name, bad := range map[string]*device{
		"a fake address":   phone.but(func(d *device) { d.origin = "https://rss.test.evil.example" }),
		"another website":  phone.but(func(d *device) { d.rpID = "evil.example" }),
		"nobody verified":  phone.but(func(d *device) { d.flags = present }),
		"nobody was there": phone.but(func(d *device) { d.flags = verified }),
		"another key":      phone.but(func(d *device) { d.key = stranger.key }),
		"another user":     phone.but(func(d *device) { d.handle = []byte("someone else") }),
		"no user":          phone.but(func(d *device) { d.handle = nil }),
		"unknown":          stranger,
		"a copied key":     key.but(func(d *device) { d.counter = 4 }),
	} {
		c := e.client()
		refused(name, c, bad.get(c.challenge()), "passkey_failed")
	}
	c = e.client()
	refused("the answer for adding one", c, phone.but(func(*device) {}).create(c.challenge()), "passkey_failed")
	refused("nothing asked", e.client(), phone.get(e.client().challenge()), "login_expired")
	c = e.client()
	c.challenge()
	refused("a challenge of another browser", c, phone.get(e.client().challenge()), "passkey_failed")

	// An answer works once, also when it is sent 20 times at the same moment.
	// Phones have no counter that would notice it.
	c = e.client()
	answer := phone.get(c.challenge())
	jars := make([]*client, 20)
	for i := range jars {
		jars[i] = e.client()
		at := &url.URL{Scheme: "https", Host: "rss.test", Path: "/api/v1/session/passkey"}
		jars[i].jar.SetCookies(at, c.jar.Cookies(at))
	}
	var wg sync.WaitGroup
	var opened atomic.Int32
	for _, j := range jars {
		wg.Go(func() {
			if j.send("POST", finish, answer).Code == 200 {
				opened.Add(1)
			}
		})
	}
	wg.Wait()
	if opened.Load() != 1 {
		t.Errorf("one answer opened %d sessions", opened.Load())
	}
	key.counter = 6
	c = e.client()
	c.call("POST", finish, key.get(c.challenge()), 200)
	c = e.client()
	refused("the same counter again", c, key.get(c.challenge()), "passkey_failed")

	// Removed passkeys and disabled accounts.
	list := decode[store.SecondFactor](t, root.call("GET", "/me/security", "", 200))
	if len(list.Passkeys) != 2 || list.Passkeys[0].Name != "Phone" || list.Passkeys[0].LastUsedAt == nil {
		t.Fatalf("%+v", list)
	}
	bob.call("DELETE", fmt.Sprintf("/me/passkeys/%d", list.Passkeys[0].ID), "", 404)
	root.call("DELETE", fmt.Sprintf("/me/passkeys/%d", list.Passkeys[0].ID), "", 204)
	c = e.client()
	refused("a removed passkey", c, phone.get(c.challenge()), "passkey_failed")
	bobs := newDevice()
	bob.add(bobs, "Bob's")
	root.call("PATCH", fmt.Sprintf("/users/%d", bobUser.ID), `{"disabled":true}`, 200)
	c = e.client()
	refused("a disabled account", c, bobs.get(c.challenge()), "passkey_failed")

	// Where only the login provider may be used, passkeys are no way around it.
	d := e.d
	d.Config = &config.Config{BaseURL: d.Config.BaseURL}
	c = e.client()
	c.h = New(d)
	c.call("POST", "/session/passkey/start", "", 409, "passkeys_unavailable")
	c.call("POST", finish, key.get("{}"), 409, "passkeys_unavailable")
}

func TestWherePasskeysWork(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]bool{
		"https://rss.example": true, "https://rss.example:8443": true, "https://rss.example:443": true, "http://localhost:8080": true,
		"https://nas":        false,
		"http://rss.example": false, "https://192.0.2.1": false, "http://127.0.0.1:8080": false, "https://[::1]": false,
	} {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		if p, err := auth.NewPasskeys(u); (p != nil) != want || err != nil && address != "https://nas" {
			t.Errorf("%s: %v %v", address, p, err)
		}
	}
	if p, err := auth.NewPasskeys(nil); p != nil || err != nil {
		t.Error("without an address:", p, err)
	}
}

func TestTimeLimits(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	hash := passwordHash()
	synctest.Test(t, func(t *testing.T) {
		st, err := store.Open(ctx, dir) // a network connection would not work in here
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		d := Deps{Config: &config.Config{PasswordLogin: true}, Store: st, Log: slog.New(slog.DiscardHandler)}
		secure(t)(&d)
		h, _ := build(d)
		e := &env{t: t, h: h, d: d}
		_, err = st.CreateUser(ctx, "root", hash, true)
		e.check(err)

		c := e.client()
		c.login("root", 200)
		time.Sleep(9 * time.Minute)
		secret, codes, step := c.withApp()
		time.Sleep(2 * time.Minute)
		c.call("DELETE", "/me/app", "", 403, "confirm_needed")
		c.call("GET", "/me/security", "", 200)

		// Logging in again replaces the session, and the old one is gone.
		before := c.jar.Cookies(&url.URL{Scheme: "https", Host: "rss.test", Path: "/"})[0].Value
		c.login("root", 202)
		c.call("DELETE", "/me/app", "", 403, "confirm_needed") // the password alone is not enough
		c.call("POST", secondStepPath, codeBody(secret, step), 401, "wrong_code")
		c.call("POST", secondStepPath, codeBody(secret, auth.AppStep(time.Now())), 200)
		if w := e.serve(req{method: "GET", path: "/me", token: before}); w.Code != 401 {
			t.Error("the old session still works")
		}
		phone := newDevice()
		c.add(phone, "Phone")
		if list := decode[struct{ Sessions []store.Session }](t, c.call("GET", "/me/security", "", 200)); len(list.Sessions) != 1 || !list.Sessions[0].Current {
			t.Errorf("%+v", list)
		}

		// What was started must be finished soon.
		late := e.client()
		late.login("root", 202)
		value := late.jar.Cookies(&url.URL{Scheme: "https", Host: "rss.test", Path: "/api/v1/session"})[0]
		answer := phone.get(late.challenge())
		time.Sleep(stepTTL)
		if w := e.serve(req{method: "POST", path: secondStepPath, body: recoveryBody(codes[0]), cookies: []*http.Cookie{value}}); w.Code != 401 || !strings.Contains(w.Body.String(), "login_expired") {
			t.Error(w.Code, w.Body)
		}
		late.call("POST", "/session/passkey", answer, 401, "login_expired")

		// The list of devices knows about when each was used.
		time.Sleep(3 * time.Hour)
		at := time.Now().Truncate(time.Second)
		c.call("GET", "/me", "", 200)
		if list := decode[struct{ Sessions []store.Session }](t, c.call("GET", "/me/security", "", 200)); !list.Sessions[0].LastSeenAt.Equal(at) {
			t.Errorf("%+v, want %v", list.Sessions, at)
		}
	})
}
