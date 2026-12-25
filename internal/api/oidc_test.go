package api

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/auth"
	"github.com/Kavinraja-G/DailyRill/internal/store"
)

var testKey = sync.OnceValue(func() *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return k
})

// fakeProvider signs in whoever sub and name say, without asking.
type fakeProvider struct {
	*httptest.Server

	mu        sync.Mutex
	sub, name string
	refuse    bool
	codes     map[string]url.Values // code -> authorization request
	issued    int
}

func (p *fakeProvider) serve(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	reply := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		reply(map[string]any{
			"issuer": p.URL, "authorization_endpoint": p.URL + "/auth", "token_endpoint": p.URL + "/token",
			"jwks_uri": p.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	case "/keys":
		k := testKey()
		reply(map[string]any{"keys": []any{map[string]any{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
			"n": b64(k.N.Bytes()), "e": b64(big.NewInt(int64(k.E)).Bytes())}}})
	case "/auth":
		q := r.URL.Query()
		back := url.Values{"state": {q.Get("state")}}
		if p.refuse {
			back.Set("error", "access_denied")
		} else {
			p.issued++
			code := "code" + big.NewInt(int64(p.issued)).String()
			p.codes[code] = q
			back.Set("code", code)
		}
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+back.Encode(), http.StatusFound)
	case "/token":
		asked, ok := p.codes[r.PostFormValue("code")]
		delete(p.codes, r.PostFormValue("code"))
		sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		if !ok || asked.Get("code_challenge") != b64(sum[:]) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1"})
		body, _ := json.Marshal(map[string]any{
			"iss": p.URL, "sub": p.sub, "aud": "client", "nonce": asked.Get("nonce"),
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(), "preferred_username": p.name,
		})
		signed := b64(header) + "." + b64(body)
		digest := sha256.Sum256([]byte(signed))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, testKey(), crypto.SHA256, digest[:])
		reply(map[string]any{"access_token": "access", "token_type": "Bearer", "id_token": signed + "." + b64(sig)})
	default:
		http.NotFound(w, r)
	}
}

func (p *fakeProvider) who(sub, name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sub, p.name = sub, name
}

type oidcEnv struct {
	*env
	p   *fakeProvider
	app string
}

func newOIDCEnv(t *testing.T, signup, passwordLogin bool) *oidcEnv {
	p := &fakeProvider{codes: map[string]url.Values{}, sub: "sub-1", name: "alice"}
	p.Server = httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(p.Close)
	app := httptest.NewUnstartedServer(nil)
	base := "http://" + app.Listener.Addr().String()
	e := newEnv(t, func(d *Deps) {
		d.Config.PasswordLogin = passwordLogin
		d.Config.OIDCName = "Fake"
		d.OIDC = auth.NewOIDC(auth.OIDCConfig{Issuer: p.URL, ClientID: "client", ClientSecret: "secret",
			RedirectURL: base + "/api/v1/auth/oidc/callback", AllowSignup: signup}, d.Store)
	})
	app.Config.Handler = e.h
	app.Start()
	t.Cleanup(app.Close)
	return &oidcEnv{e, p, base}
}

type browser struct {
	t *testing.T
	*http.Client
	app string
}

func (e *oidcEnv) browser(session string) *browser {
	jar, err := cookiejar.New(nil)
	e.check(err)
	if session != "" {
		u, _ := url.Parse(e.app)
		jar.SetCookies(u, []*http.Cookie{{Name: sessionCookie, Value: session, Path: "/"}})
	}
	return &browser{e.t, &http.Client{Jar: jar, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, e.app}
}

// visit fetches one address and returns where it redirects to.
func (b *browser) visit(address string) (status int, location string) {
	b.t.Helper()
	res, err := b.Get(address)
	if err != nil {
		b.t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode, res.Header.Get("Location")
}

// toCallback goes as far as the address the provider sends the browser back to.
func (b *browser) toCallback(query string) string {
	b.t.Helper()
	status, provider := b.visit(b.app + "/api/v1/auth/oidc/start" + query)
	if status != http.StatusSeeOther {
		b.t.Fatal("start:", status, provider)
	}
	_, callback := b.visit(provider)
	return callback
}

// linkCallback does the same for connecting the provider to an account.
func (b *browser) linkCallback() string {
	b.t.Helper()
	res, err := b.Post(b.app+"/api/v1/me/oidc", "application/json", nil)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	var to struct{ URL string }
	if json.NewDecoder(res.Body).Decode(&to); res.StatusCode != 200 {
		b.t.Fatal("link:", res.StatusCode)
	}
	_, callback := b.visit(to.URL)
	return callback
}

func (b *browser) link(want string) {
	b.t.Helper()
	if _, to := b.visit(b.linkCallback()); to != want {
		b.t.Fatalf("callback redirected to %q, want %q", to, want)
	}
}

func (b *browser) signIn(query, want string) {
	b.t.Helper()
	if _, to := b.visit(b.toCallback(query)); to != want {
		b.t.Fatalf("callback redirected to %q, want %q", to, want)
	}
}

func (b *browser) me() (int, string) {
	b.t.Helper()
	res, err := b.Get(b.app + "/api/v1/me")
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	var u struct{ Username string }
	json.NewDecoder(res.Body).Decode(&u)
	return res.StatusCode, u.Username
}

func TestOIDCSignUp(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ signup, hasAdmin bool }{"sign-up off": {false, true}, "not set up yet": {true, false}} {
		t.Run(name, func(t *testing.T) {
			e := newOIDCEnv(t, c.signup, true)
			if c.hasAdmin {
				e.user("alice", true)
			}
			b := e.browser("")
			b.signIn("", "/login?error=signup_refused")
			users, err := e.d.Store.Users(ctx)
			e.check(err)
			if status, _ := b.me(); status != 401 || len(users) > 1 {
				t.Fatal(status, users)
			}
		})
	}
}

func TestOIDCFlow(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t, true, false)
	admin, _ := e.user("alice", true)
	_, bobToken := e.user("bob", false)
	_, carolToken := e.user("carol", false)

	// Password login is off; OIDC still works.
	if body := e.call("", "GET", "/status", "", 200); !strings.Contains(body, `"password_login":false`) || !strings.Contains(body, `"name":"Fake"`) {
		t.Error(body)
	}
	if body := e.call("", "POST", "/session", `{"username":"alice","password":"long enough password"}`, 403); !strings.Contains(body, "password_login_off") {
		t.Error(body)
	}

	// Sign-up with a name that is taken gives a new account, not the old one.
	first := e.browser("")
	callback := first.toCallback("")
	if _, to := first.visit(callback); to != "/" {
		t.Fatal(to)
	}
	if _, name := first.me(); name != "alice-2" {
		t.Fatal("signed in as", name)
	}
	if u, err := e.d.Store.UserByName(ctx, admin.Username); err != nil || u.OIDCLinked {
		t.Fatal("the existing account was linked:", u, err)
	}
	again := e.browser("")
	again.signIn("", "/")
	if _, name := again.me(); name != "alice-2" {
		t.Fatal("second sign-in as", name)
	}

	// A callback works once, in any browser.
	for _, b := range []*browser{first, e.browser("")} {
		if _, to := b.visit(callback); to != "/login?error=login_failed" {
			t.Error("replay redirected to", to)
		}
	}
	// And only in the browser that started it.
	stolen := e.browser("").toCallback("")
	if _, to := e.browser("").visit(stolen); to != "/login?error=login_failed" {
		t.Error("another browser finished the login:", to)
	}

	// Linking.
	e.p.who("sub-bob", "someone")
	bob := e.browser(bobToken)
	bob.link("/?settings=account")
	fresh := e.browser("")
	fresh.signIn("", "/")
	if _, name := fresh.me(); name != "bob" {
		t.Error("linked identity signs in as", name)
	}
	carol := e.browser(carolToken)
	carol.link("/?settings=account&error=already_linked")
	if u, err := e.d.Store.UserByIdentity(ctx, e.p.URL, "sub-bob"); err != nil || u.Username != "bob" {
		t.Error("identity moved:", u.Username, err)
	}
	// Logged out between start and callback.
	e.p.who("sub-carol", "carol")
	pending := carol.linkCallback()
	e.call(carolToken, "DELETE", "/session", "", 204)
	if _, to := carol.visit(pending); to != "/login?error=login_failed" {
		t.Error("linked without a session:", to)
	}
	if _, err := e.d.Store.UserByIdentity(ctx, e.p.URL, "sub-carol"); err == nil {
		t.Error("identity was linked")
	}

	// Confirming who they are: the provider must ask, and they get a new session.
	e.srv.freshLogin = 0
	e.call(bobToken, "POST", "/me/oidc", "", 403)
	start := func(query string) string {
		_, provider := e.browser("").visit(e.app + "/api/v1/auth/oidc/start" + query)
		return provider
	}
	if !strings.Contains(start("?again=1"), "prompt=login") || strings.Contains(start(""), "prompt") {
		t.Error("the provider is not asked to confirm, or always is")
	}
	e.p.who("sub-bob", "someone")
	bob.signIn("?again=1", "/?settings=security")
	e.call(bobToken, "GET", "/me", "", 401)
	if _, name := bob.me(); name != "bob" {
		t.Error("confirmed as", name)
	}

	// A disabled account gets no session.
	linked, err := e.d.Store.UserByIdentity(ctx, e.p.URL, "sub-bob")
	e.check(err)
	off := true
	_, err = e.d.Store.UpdateUser(ctx, linked.ID, store.UserUpdate{Disabled: &off})
	e.check(err)
	e.p.who("sub-bob", "someone")
	denied := e.browser("")
	denied.signIn("", "/login?error=account_disabled")
	if status, _ := denied.me(); status != 401 {
		t.Error("disabled account has a session")
	}

	e.p.mu.Lock()
	e.p.refuse = true
	e.p.mu.Unlock()
	e.browser("").signIn("", "/login?error=provider_refused")
}

// Someone who was in an account once must not keep a way in through the provider.
func TestDisconnectProvider(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t, false, true)
	e.user("root", true)
	bobUser, bobToken := e.user("bob", false)
	const refused = "/login?error=signup_refused"
	bob := func() string { t.Helper(); return e.call(bobToken, "GET", "/me", "", 200) }

	// The attacker has a session of bob and connects a login of their own.
	other, hash := auth.NewToken()
	e.check(e.d.Store.CreateSession(ctx, store.NewSession{TokenHash: hash, UserID: bobUser.ID, TTL: time.Hour}))
	e.p.who("sub-evil", "evil")
	attacker := e.browser(other)
	attacker.link("/?settings=account")
	if !strings.Contains(bob(), `"oidc_linked":true`) {
		t.Fatal("not connected")
	}
	// A second one would go unnoticed, so there is none, however it is tried.
	if body := e.call(bobToken, "POST", "/me/oidc", "", 409); !strings.Contains(body, "already_connected") {
		t.Error(body)
	}
	if err := e.d.Store.LinkIdentity(ctx, bobUser.ID, e.p.URL, "sub-second"); !errors.Is(err, store.ErrConflict) {
		t.Error("a second login was connected:", err)
	}

	e.call(bobToken, "DELETE", "/me/oidc", "", 204)
	if !strings.Contains(bob(), `"oidc_linked":false`) {
		t.Error("still connected")
	}
	if status, _ := attacker.me(); status != 401 {
		t.Error("the attacker's session goes on:", status)
	}
	e.browser("").signIn("", refused)

	// What the attacker had started before that is worth nothing either.
	other, hash = auth.NewToken()
	e.check(e.d.Store.CreateSession(ctx, store.NewSession{TokenHash: hash, UserID: bobUser.ID, TTL: time.Hour}))
	attacker = e.browser(other)
	callback := attacker.linkCallback()
	e.call(bobToken, "DELETE", "/me/oidc", "", 204)
	if _, to := attacker.visit(callback); to != "/login?error=login_failed" || strings.Contains(bob(), `"oidc_linked":true`) {
		t.Error("connected with something started before:", to)
	}

	// An admin can do it for others, but not lock them out.
	admin := e.client()
	admin.login("root", 200)
	path := fmt.Sprintf("/users/%d", bobUser.ID)
	e.check(e.d.Store.LinkIdentity(ctx, bobUser.ID, e.p.URL, "sub-evil"))
	admin.call("PATCH", path, `{"oidc_linked":true}`, 400)
	if body := admin.call("PATCH", path, `{"oidc_linked":false}`, 200); !strings.Contains(body, `"oidc_linked":false`) {
		t.Error(body)
	}
	e.browser("").signIn("", refused)
	e.call(bobToken, "GET", "/me", "", 401)

	only, err := e.d.Store.CreateUserWithIdentity(ctx, "only", e.p.URL, "sub-only")
	e.check(err)
	e.p.who("sub-only", "only")
	carol := e.client()
	token, hash := auth.NewToken()
	e.check(e.d.Store.CreateSession(ctx, store.NewSession{TokenHash: hash, UserID: only.ID, TTL: time.Hour}))
	carol.jar.SetCookies(&url.URL{Scheme: "https", Host: "rss.test", Path: "/"}, []*http.Cookie{{Name: sessionCookie, Value: token, Path: "/"}})
	carol.call("DELETE", "/me/oidc", "", 409, "no_password")
	path = fmt.Sprintf("/users/%d", only.ID)
	admin.call("PATCH", path, `{"oidc_linked":false}`, 409, "no_password")
	carol.call("GET", "/me", "", 200)
	admin.call("PATCH", path, `{"oidc_linked":false,"password":"some other words 27"}`, 200) // both at once
	e.browser("").signIn("", refused)
}

// Where only the provider may be used, disconnecting would lock people out.
func TestDisconnectWithoutPasswordLogin(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t, false, false)
	root, token := e.user("root", true)
	bob, _ := e.user("bob", false)
	for _, u := range []store.User{root, bob} {
		e.check(e.d.Store.LinkIdentity(ctx, u.ID, e.p.URL, u.Username))
	}
	for _, q := range []req{{method: "DELETE", path: "/me/oidc"}, {method: "PATCH", path: fmt.Sprintf("/users/%d", bob.ID), body: `{"oidc_linked":false}`}} {
		q.token = token
		if w := e.serve(q); w.Code != 409 || !strings.Contains(w.Body.String(), "password_login_off") {
			t.Errorf("%s %s: %d %s", q.method, q.path, w.Code, w.Body)
		}
	}
	for _, u := range []store.User{root, bob} {
		if u, err := e.d.Store.User(ctx, u.ID); err != nil || !u.OIDCLinked {
			t.Error(u.Username, "was disconnected", err)
		}
	}
}

// The way back from the provider may lead to another copy of the server.
func TestOIDCAcrossServers(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t, true, true)
	e.user("root", true)
	second := e.d
	second.OIDC = auth.NewOIDC(auth.OIDCConfig{Issuer: e.p.URL, ClientID: "client", ClientSecret: "secret",
		RedirectURL: e.app + "/api/v1/auth/oidc/callback", AllowSignup: true}, second.Store)
	other := httptest.NewServer(New(second))
	defer other.Close()

	b := e.browser("")
	callback := b.toCallback("")
	back := strings.Replace(callback, e.app, other.URL, 1)
	if status, to := b.visit(back); status != http.StatusSeeOther || to != "/" {
		t.Fatalf("other server: %d %s", status, to)
	}
	if status, me := b.me(); status != 200 || !strings.Contains(me, "alice") {
		t.Errorf("session on the first server: %d %s", status, me)
	}
	for _, again := range []string{back, callback} {
		if _, to := b.visit(again); to != "/login?error=login_failed" {
			t.Errorf("replay led to %s", to)
		}
	}
}

func TestHangingProviderLeavesPasswordLoginAlone(t *testing.T) {
	t.Parallel()
	asked := make(chan bool, 10)
	stop := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked <- true; <-stop }))
	defer provider.Close()
	e := newEnv(t, func(d *Deps) {
		d.OIDC = auth.NewOIDC(auth.OIDCConfig{Issuer: provider.URL, ClientID: "c", ClientSecret: "s", RedirectURL: "http://x/cb"}, d.Store)
	})
	e.user("root", true)
	app := httptest.NewServer(e.h)
	defer app.Close()
	defer close(stop) // first, or closing the others would wait for it
	for range 4 {
		go http.Get(app.URL + "/api/v1/auth/oidc/start")
	}
	for range 4 {
		<-asked
	}
	// Looked up and not measured: on a busy machine any login takes a while.
	if waiting, taken := len(e.srv.oidcStarts), len(e.srv.logins); waiting != 4 || taken != 0 {
		t.Errorf("%d wait for the provider and take %d places of password logins", waiting, taken)
	}
	e.call("", "POST", "/session", `{"username":"root","password":"wrong"}`, 401)
}
