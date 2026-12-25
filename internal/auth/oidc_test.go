package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var testKey, otherKey = mustKey(), mustKey()

func mustKey() *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return k
}

type fakeProvider struct {
	*httptest.Server

	mu       sync.Mutex
	down     bool
	signKey  *rsa.PrivateKey
	claims   map[string]any // overrides for the ID token; a nil value removes the claim
	userInfo map[string]any
	codes    map[string]url.Values // code -> authorization request
}

func newFakeProvider(t *testing.T) *fakeProvider {
	p := &fakeProvider{signKey: testKey, claims: map[string]any{}, codes: map[string]url.Values{}}
	p.Server = httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(p.Close)
	return p
}

func (p *fakeProvider) serve(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.down {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	reply := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		reply(map[string]any{
			"issuer":                                p.URL,
			"authorization_endpoint":                p.URL + "/auth",
			"token_endpoint":                        p.URL + "/token",
			"jwks_uri":                              p.URL + "/keys",
			"userinfo_endpoint":                     p.URL + "/userinfo",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	case "/keys":
		reply(map[string]any{"keys": []any{map[string]any{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
			"n": b64(testKey.N.Bytes()),
			"e": b64(big.NewInt(int64(testKey.E)).Bytes()),
		}}})
	case "/token":
		auth, ok := p.codes[r.PostFormValue("code")]
		delete(p.codes, r.PostFormValue("code"))
		sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		if !ok || auth.Get("code_challenge_method") != "S256" || auth.Get("code_challenge") != b64(sum[:]) {
			w.WriteHeader(http.StatusBadRequest)
			reply(map[string]any{"error": "invalid_grant", "error_description": r.PostFormValue("code")})
			return
		}
		claims := map[string]any{
			"iss": p.URL, "sub": "user-1", "aud": "client", "nonce": auth.Get("nonce"),
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
			"email": "alice@Example.com", "email_verified": true,
			"preferred_username": "alice", "groups": []string{"readers", "admins"},
		}
		for k, v := range p.claims {
			if v == nil {
				delete(claims, k)
			} else {
				claims[k] = v
			}
		}
		header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1"})
		body, _ := json.Marshal(claims)
		signed := b64(header) + "." + b64(body)
		digest := sha256.Sum256([]byte(signed))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, p.signKey, crypto.SHA256, digest[:])
		reply(map[string]any{"access_token": "access", "token_type": "Bearer", "id_token": signed + "." + b64(sig)})
	case "/userinfo":
		if p.userInfo == nil || r.Header.Get("Authorization") != "Bearer access" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		reply(p.userInfo)
	default:
		http.NotFound(w, r)
	}
}

// authorize plays the browser's visit to the authorization endpoint and returns a code.
func (p *fakeProvider) authorize(t *testing.T, redirect string) string {
	t.Helper()
	u, err := url.Parse(redirect)
	if err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	code := "code-" + u.Query().Get("state")
	p.codes[code] = u.Query()
	return code
}

func (p *fakeProvider) client(cfg OIDCConfig) *OIDC {
	cfg.Issuer, cfg.ClientID, cfg.ClientSecret = p.URL, "client", "secret"
	cfg.RedirectURL = "http://app.example/callback"
	return NewOIDC(cfg, memory{})
}

func login(t *testing.T, p *fakeProvider, o *OIDC) (*Identity, error) {
	t.Helper()
	redirect, state, err := o.Start(context.Background(), 0, false)
	if err != nil {
		t.Fatal(err)
	}
	return o.Finish(context.Background(), state, state, p.authorize(t, redirect))
}

func TestOIDCSuccess(t *testing.T) {
	p := newFakeProvider(t)
	o := p.client(OIDCConfig{})
	redirect, state, err := o.Start(context.Background(), 42, false)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(redirect)
	q := u.Query()
	if q.Get("state") != state || q.Get("nonce") == "" || q.Get("code_challenge_method") != "S256" || q.Get("scope") != "openid profile email" {
		t.Fatalf("bad authorization URL %s", redirect)
	}
	id, err := o.Finish(context.Background(), state, state, p.authorize(t, redirect))
	if err != nil {
		t.Fatal(err)
	}
	if id.Issuer != p.URL || id.Subject != "user-1" || id.Email != "alice@Example.com" || !id.EmailVerified ||
		id.Username != "alice" || !slices.Equal(id.Groups, []string{"readers", "admins"}) || id.LinkUserID != 42 {
		t.Fatalf("identity %+v", id)
	}
}

func TestOIDCBadTokens(t *testing.T) {
	cases := map[string]struct {
		claims map[string]any
		key    *rsa.PrivateKey
	}{
		"wrong issuer":   {claims: map[string]any{"iss": "https://evil.example"}},
		"wrong audience": {claims: map[string]any{"aud": "someone-else"}},
		"extra audience": {claims: map[string]any{"aud": []string{"client", "other"}}},
		"wrong azp":      {claims: map[string]any{"azp": "other"}},
		"wrong nonce":    {claims: map[string]any{"nonce": "replayed"}},
		"no nonce":       {claims: map[string]any{"nonce": nil}},
		"no subject":     {claims: map[string]any{"sub": nil}},
		"expired":        {claims: map[string]any{"exp": time.Now().Add(-time.Minute).Unix()}},
		"bad signature":  {key: otherKey},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := newFakeProvider(t)
			maps.Copy(p.claims, c.claims)
			if c.key != nil {
				p.signKey = c.key
			}
			id, err := login(t, p, p.client(OIDCConfig{}))
			if id != nil || !errors.Is(err, ErrExchange) {
				t.Fatalf("got %+v, %v", id, err)
			}
		})
	}
}

func TestOIDCBadCode(t *testing.T) {
	p := newFakeProvider(t)
	o := p.client(OIDCConfig{})
	for _, code := range []string{"", "secret-code"} {
		_, state, err := o.Start(context.Background(), 0, false)
		if err != nil {
			t.Fatal(err)
		}
		_, err = o.Finish(context.Background(), state, state, code)
		if !errors.Is(err, ErrExchange) {
			t.Fatalf("got %v", err)
		}
		if strings.Contains(err.Error(), "secret-code") {
			t.Fatalf("code leaked: %v", err)
		}
	}
}

func TestOIDCState(t *testing.T) {
	ctx := context.Background()
	p := newFakeProvider(t)
	o := p.client(OIDCConfig{})
	start := func() (state, code string) {
		redirect, state, err := o.Start(ctx, 0, false)
		if err != nil {
			t.Fatal(err)
		}
		return state, p.authorize(t, redirect)
	}
	bad := func(name, browser, state, code string) {
		t.Helper()
		if _, err := o.Finish(ctx, browser, state, code); !errors.Is(err, ErrBadState) {
			t.Errorf("%s: got %v", name, err)
		}
	}

	state, code := start()
	bad("tampered", state+"x", state+"x", code)
	bad("empty", "", "", code)

	bad("mismatched browser state", "other", state, code)
	bad("consumed by the failure", state, state, code)

	state, code = start()
	if _, err := o.Finish(ctx, state, state, code); err != nil {
		t.Fatal(err)
	}
	bad("replayed", state, state, code)

	state, code = start()
	o.now = func() time.Time { return time.Now().Add(pendingTTL) }
	bad("expired", state, state, code)
}

func TestOIDCProviderRecovers(t *testing.T) {
	p := newFakeProvider(t)
	p.down = true
	o := p.client(OIDCConfig{})
	if _, _, err := o.Start(context.Background(), 0, false); !errors.Is(err, ErrExchange) {
		t.Fatalf("got %v", err)
	}
	p.mu.Lock()
	p.down = false
	p.mu.Unlock()
	if _, err := login(t, p, o); err != nil {
		t.Fatal(err)
	}
}

func TestOIDCUserInfo(t *testing.T) {
	bare := map[string]any{"email": nil, "email_verified": nil, "preferred_username": nil, "groups": nil}

	t.Run("fills missing claims", func(t *testing.T) {
		p := newFakeProvider(t)
		p.claims = bare
		p.userInfo = map[string]any{"sub": "user-1", "email": "bob@example.com", "email_verified": "true", "roles": "staff"}
		id, err := login(t, p, p.client(OIDCConfig{GroupsClaim: "roles"}))
		if err != nil {
			t.Fatal(err)
		}
		if id.Email != "bob@example.com" || !id.EmailVerified || id.Username != "bob" || !slices.Equal(id.Groups, []string{"staff"}) {
			t.Fatalf("identity %+v", id)
		}
	})
	t.Run("verification of another address is ignored", func(t *testing.T) {
		p := newFakeProvider(t)
		p.claims = map[string]any{"email_verified": nil}
		p.userInfo = map[string]any{"sub": "user-1", "email": "other@example.com", "email_verified": true}
		id, err := login(t, p, p.client(OIDCConfig{}))
		if err != nil || id.EmailVerified || id.Email != "alice@Example.com" {
			t.Fatalf("got %+v, %v", id, err)
		}
	})
	t.Run("subject mismatch", func(t *testing.T) {
		p := newFakeProvider(t)
		p.claims = bare
		p.userInfo = map[string]any{"sub": "user-2"}
		if _, err := login(t, p, p.client(OIDCConfig{})); !errors.Is(err, ErrExchange) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("unavailable", func(t *testing.T) {
		p := newFakeProvider(t)
		p.claims = map[string]any{"email": nil, "email_verified": nil, "preferred_username": nil, "name": "Carol C"}
		id, err := login(t, p, p.client(OIDCConfig{}))
		if err != nil || id.Username != "Carol C" || id.Email != "" || id.EmailVerified {
			t.Fatalf("got %+v, %v", id, err)
		}
	})
}

func TestSignupAllowed(t *testing.T) {
	domains := OIDCConfig{AllowSignup: true, AllowedDomains: []string{"example.com"}}
	groups := OIDCConfig{AllowSignup: true, AllowedGroups: []string{"staff"}}
	both := OIDCConfig{AllowSignup: true, AllowedGroups: []string{"staff"}, AllowedDomains: []string{"example.com"}}
	verified := func(email string) Identity { return Identity{Email: email, EmailVerified: true} }
	cases := []struct {
		name string
		cfg  OIDCConfig
		id   Identity
		want bool
	}{
		{"disabled", OIDCConfig{}, verified("a@example.com"), false},
		{"open", OIDCConfig{AllowSignup: true}, Identity{}, true},
		{"domain", domains, verified("a@EXAMPLE.com"), true},
		{"unverified", domains, Identity{Email: "a@example.com"}, false},
		{"subdomain", domains, verified("a@mail.example.com"), false},
		{"suffix", domains, verified("a@badexample.com"), false},
		{"two ats", domains, verified("a@example.com@evil.com"), false},
		{"no local part", domains, verified("@example.com"), false},
		{"group", groups, Identity{Groups: []string{"x", "staff"}}, true},
		{"wrong group", groups, Identity{Groups: []string{"Staff"}}, false},
		{"either: group", both, Identity{Groups: []string{"staff"}}, true},
		{"either: domain", both, verified("a@example.com"), true},
		{"either: neither", both, verified("a@other.com"), false},
	}
	for _, c := range cases {
		if got := NewOIDC(c.cfg, nil).SignupAllowed(&c.id); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

// memory stands in for the database.
type memory map[string]Pending

func (m memory) SavePending(_ context.Context, token string, p Pending, _ time.Time) error {
	m[token] = p
	return nil
}

func (m memory) TakePending(_ context.Context, kind, token string, now time.Time) (Pending, error) {
	p, ok := m[token]
	delete(m, token)
	if !ok || p.Kind != kind || !now.Before(p.Expires) {
		return p, errors.New("unknown")
	}
	return p, nil
}
