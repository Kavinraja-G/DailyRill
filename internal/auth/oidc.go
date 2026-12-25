package auth

import (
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
	cfg     OIDCConfig
	pending PendingStore
	client  *http.Client
	now     func() time.Time

	mu       sync.Mutex
	provider *oidc.Provider
}

// Pending is what one request starts and a later one finishes.
type Pending struct {
	Kind    string
	UserID  int64 // 0 if not known yet
	Data    string
	Expires time.Time
}

// PendingStore keeps them by a token that only the browser knows. Taking one
// removes it, and gives an error if there is none or it is too old. The database
// does this, because the later request may reach another copy of the server.
type PendingStore interface {
	SavePending(ctx context.Context, token string, p Pending, now time.Time) error
	TakePending(ctx context.Context, kind, token string, now time.Time) (Pending, error)
}

const pendingOIDC = "oidc"

// NewOIDC does no network I/O; the provider is discovered on first use.
func NewOIDC(cfg OIDCConfig, pending PendingStore) *OIDC {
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
		pending: pending,
	}
}

// Start begins a login and returns where to send the browser, plus the state to keep in its cookie.
// With ask, the provider shall not let someone through just because they are still logged in there.
func (o *OIDC) Start(ctx context.Context, linkUserID int64, ask bool) (redirectURL, state string, err error) {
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
	now := o.now()
	login := Pending{Kind: pendingOIDC, UserID: linkUserID, Data: nonce + " " + verifier, Expires: now.Add(pendingTTL)}
	if err := o.pending.SavePending(ctx, state, login, now); err != nil {
		return "", "", err
	}
	options := []oauth2.AuthCodeOption{oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)}
	if ask {
		options = append(options, oauth2.SetAuthURLParam("prompt", "login"))
	}
	redirectURL = o.oauthConfig(provider).AuthCodeURL(state, options...)
	return redirectURL, state, nil
}

// Finish completes the login started with state.
func (o *OIDC) Finish(ctx context.Context, browserState, state, code string) (*Identity, error) {
	// Taken before any check so a state cannot be tried twice.
	login, err := o.pending.TakePending(ctx, pendingOIDC, state, o.now())
	if err != nil || subtle.ConstantTimeCompare([]byte(browserState), []byte(state)) != 1 {
		return nil, ErrBadState
	}
	nonce, verifier, _ := strings.Cut(login.Data, " ")
	if code == "" {
		return nil, fmt.Errorf("%w: no authorization code", ErrExchange)
	}
	provider, err := o.discover(ctx)
	if err != nil {
		return nil, err
	}
	ctx = oidc.ClientContext(ctx, o.client)

	token, err := o.oauthConfig(provider).Exchange(ctx, code, oauth2.VerifierOption(verifier))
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
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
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
		LinkUserID: login.UserID,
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
