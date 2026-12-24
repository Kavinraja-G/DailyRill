package auth

import (
	"container/list"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	providerTimeout = 10 * time.Second
	pendingTTL      = 10 * time.Minute
	maxPending      = 10_000
)

var (
	ErrBadState = errors.New("auth: invalid or expired login state")
	ErrExchange = errors.New("auth: sign-in with the identity provider failed")
)

type OIDCConfig struct {
	Issuer, ClientID, ClientSecret, RedirectURL string
	Scopes                                      []string // default: openid profile email
	GroupsClaim                                 string   // default: groups
	AllowSignup                                 bool
	AllowedGroups, AllowedDomains               []string
}

type Identity struct {
	Issuer, Subject, Email string
	EmailVerified          bool
	Username               string
	Groups                 []string
	LinkUserID             int64 // 0 means a normal login
}

type OIDC struct {
	cfg    OIDCConfig
	client *http.Client
	now    func() time.Time

	mu       sync.Mutex
	provider *oidc.Provider
	pending  map[string]*list.Element
	order    *list.List // oldest login at the front
}

type pendingLogin struct {
	state, nonce, verifier string
	linkUserID             int64
	expires                time.Time
}

// NewOIDC does no network I/O; the provider is discovered on first use.
func NewOIDC(cfg OIDCConfig) *OIDC {
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{oidc.ScopeOpenID, "profile", "email"}
	} else if !slices.Contains(cfg.Scopes, oidc.ScopeOpenID) {
		cfg.Scopes = append([]string{oidc.ScopeOpenID}, cfg.Scopes...)
	}
	if cfg.GroupsClaim == "" {
		cfg.GroupsClaim = "groups"
	}
	return &OIDC{
		cfg:     cfg,
		client:  &http.Client{Timeout: providerTimeout},
		now:     time.Now,
		pending: map[string]*list.Element{},
		order:   list.New(),
	}
}

// Start begins a login and returns where to send the browser, plus the state to keep in its cookie.
func (o *OIDC) Start(ctx context.Context, linkUserID int64) (redirectURL, state string, err error) {
	provider, err := o.discover(ctx)
	if err != nil {
		return "", "", err
	}
	state, err = randomString()
	if err != nil {
		return "", "", err
	}
	nonce, err := randomString()
	if err != nil {
		return "", "", err
	}
	verifier := oauth2.GenerateVerifier()
	o.remember(&pendingLogin{state: state, nonce: nonce, verifier: verifier, linkUserID: linkUserID})
	redirectURL = o.oauthConfig(provider).AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
	return redirectURL, state, nil
}

// Finish completes the login started with state.
func (o *OIDC) Finish(ctx context.Context, browserState, state, code string) (*Identity, error) {
	// Taken before any check so a state cannot be tried twice.
	login := o.take(state)
	if subtle.ConstantTimeCompare([]byte(browserState), []byte(state)) != 1 || login == nil || !o.now().Before(login.expires) {
		return nil, ErrBadState
	}
	if code == "" {
		return nil, fmt.Errorf("%w: no authorization code", ErrExchange)
	}
	provider, err := o.discover(ctx)
	if err != nil {
		return nil, err
	}
	ctx = oidc.ClientContext(ctx, o.client)

	token, err := o.oauthConfig(provider).Exchange(ctx, code, oauth2.VerifierOption(login.verifier))
	if err != nil {
		// The underlying error carries the response body, which may echo secrets.
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.Response != nil {
			return nil, fmt.Errorf("%w: token endpoint returned status %d", ErrExchange, re.Response.StatusCode)
		}
		return nil, fmt.Errorf("%w: token request failed", ErrExchange)
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok || raw == "" {
		return nil, fmt.Errorf("%w: no ID token in response", ErrExchange)
	}
	idToken, err := provider.Verifier(&oidc.Config{ClientID: o.cfg.ClientID, Now: o.now}).Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("%w: verify ID token: %v", ErrExchange, err)
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(login.nonce)) != 1 {
		return nil, fmt.Errorf("%w: nonce mismatch", ErrExchange)
	}
	if idToken.Subject == "" {
		return nil, fmt.Errorf("%w: ID token has no subject", ErrExchange)
	}
	claims := map[string]any{}
	if err := idToken.Claims(&claims); err != nil {
		return nil, fmt.Errorf("%w: unreadable ID token claims", ErrExchange)
	}
	if azp, ok := claims["azp"]; (ok || len(idToken.Audience) > 1) && azp != o.cfg.ClientID {
		return nil, fmt.Errorf("%w: ID token was issued to another client", ErrExchange)
	}
	if err := o.addUserInfo(ctx, provider, token, idToken.Subject, claims); err != nil {
		return nil, err
	}

	id := &Identity{
		Issuer:     idToken.Issuer,
		Subject:    idToken.Subject,
		Email:      stringClaim(claims, "email"),
		Groups:     groupsClaim(claims[o.cfg.GroupsClaim]),
		LinkUserID: login.linkUserID,
	}
	id.EmailVerified = id.Email != "" && (claims["email_verified"] == true || claims["email_verified"] == "true")
	id.Username = stringClaim(claims, "preferred_username")
	if id.Username == "" {
		id.Username, _, _ = strings.Cut(id.Email, "@")
	}
	if id.Username == "" {
		id.Username = stringClaim(claims, "name")
	}
	return id, nil
}

// SignupAllowed reports whether an unknown identity may get a new account.
func (o *OIDC) SignupAllowed(id *Identity) bool {
	if !o.cfg.AllowSignup || id == nil {
		return false
	}
	if len(o.cfg.AllowedGroups) == 0 && len(o.cfg.AllowedDomains) == 0 {
		return true
	}
	for _, g := range id.Groups {
		if slices.Contains(o.cfg.AllowedGroups, g) {
			return true
		}
	}
	at := strings.LastIndex(id.Email, "@")
	if !id.EmailVerified || at < 1 {
		return false
	}
	domain := id.Email[at+1:]
	// EqualFold alone would match some non-ASCII lookalikes, such as the long s.
	if domain == "" || strings.ContainsFunc(domain, func(r rune) bool { return r > unicode.MaxASCII }) {
		return false
	}
	return slices.ContainsFunc(o.cfg.AllowedDomains, func(d string) bool { return strings.EqualFold(d, domain) })
}

// addUserInfo fills claims missing from the ID token. An unreachable userinfo endpoint
// is not fatal: the missing claims stay empty, which SignupAllowed treats as no match.
func (o *OIDC) addUserInfo(ctx context.Context, provider *oidc.Provider, token *oauth2.Token, subject string, claims map[string]any) error {
	complete := true
	for _, name := range []string{"email", "email_verified", "preferred_username", o.cfg.GroupsClaim} {
		if _, ok := claims[name]; !ok {
			complete = false
		}
	}
	if complete || provider.UserInfoEndpoint() == "" {
		return nil
	}
	info, err := provider.UserInfo(ctx, oauth2.StaticTokenSource(token))
	if err != nil {
		return nil
	}
	if info.Subject != subject {
		return fmt.Errorf("%w: userinfo is for a different subject", ErrExchange)
	}
	extra := map[string]any{}
	if err := info.Claims(&extra); err != nil {
		return nil
	}
	// email_verified only means something together with the address it was issued for.
	switch email := stringClaim(claims, "email"); {
	case email == "":
		delete(claims, "email")
		delete(claims, "email_verified")
	case !strings.EqualFold(email, stringClaim(extra, "email")):
		delete(extra, "email_verified")
	}
	for name, value := range extra {
		if _, ok := claims[name]; !ok {
			claims[name] = value
		}
	}
	return nil
}

func (o *OIDC) discover(ctx context.Context) (*oidc.Provider, error) {
	o.mu.Lock()
	provider := o.provider
	o.mu.Unlock()
	if provider != nil {
		return provider, nil
	}
	// Not under the lock: a slow provider must not queue every login behind one request.
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, o.client), o.cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("%w: provider discovery: %v", ErrExchange, err)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.provider == nil {
		o.provider = provider
	}
	return o.provider, nil
}

func (o *OIDC) oauthConfig(provider *oidc.Provider) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     o.cfg.ClientID,
		ClientSecret: o.cfg.ClientSecret,
		RedirectURL:  o.cfg.RedirectURL,
		Endpoint:     provider.Endpoint(),
		Scopes:       o.cfg.Scopes,
	}
}

func (o *OIDC) remember(login *pendingLogin) {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := o.now()
	login.expires = now.Add(pendingTTL)
	for front := o.order.Front(); front != nil && !now.Before(front.Value.(*pendingLogin).expires); front = o.order.Front() {
		o.forget(front)
	}
	if o.order.Len() >= maxPending {
		o.forget(o.order.Front())
	}
	o.pending[login.state] = o.order.PushBack(login)
}

func (o *OIDC) take(state string) *pendingLogin {
	o.mu.Lock()
	defer o.mu.Unlock()
	el, ok := o.pending[state]
	if !ok {
		return nil
	}
	return o.forget(el)
}

func (o *OIDC) forget(el *list.Element) *pendingLogin {
	login := o.order.Remove(el).(*pendingLogin)
	delete(o.pending, login.state)
	return login
}

func randomString() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("auth: generate random value: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func stringClaim(claims map[string]any, name string) string {
	s, _ := claims[name].(string)
	return s
}

func groupsClaim(v any) []string {
	switch v := v.(type) {
	case string:
		if v != "" {
			return []string{v}
		}
	case []any:
		var groups []string
		for _, item := range v {
			if s, ok := item.(string); ok {
				groups = append(groups, s)
			}
		}
		return groups
	}
	return nil
}
