// Package api serves /api/v1, described by api/openapi.yaml, and the web app.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/auth"
	"github.com/Kavinraja-G/DailyRill/internal/config"
	"github.com/Kavinraja-G/DailyRill/internal/events"
	"github.com/Kavinraja-G/DailyRill/internal/feed"
	"github.com/Kavinraja-G/DailyRill/internal/scheduler"
	"github.com/Kavinraja-G/DailyRill/internal/store"
	"github.com/Kavinraja-G/DailyRill/internal/userdata"
)

type Deps struct {
	Config    *config.Config
	Store     *store.Store
	Scheduler *scheduler.Scheduler
	Fetcher   *feed.Fetcher
	Bus       *events.Bus
	OIDC      *auth.OIDC      // nil when not set up
	Key       *auth.SecretKey // nil without one, as with Postgres and no setting
	Passkeys  *auth.Passkeys  // nil where they cannot work
	Web       fs.FS           // nil when built without the web app
	Log       *slog.Logger
	Version   string
}

type server struct {
	Deps
	// logins holds a slot for each login being checked. The database handles one
	// write at a time, so a flood of logins must not fill its queue.
	logins chan struct{}
	// oidcStarts is the same for logins through a provider. They are apart, so
	// that a provider that does not answer cannot hold up password logins.
	oidcStarts chan struct{}
	// imports limits how many large files are worked on at once.
	imports chan struct{}
	// fetches is the same for people who wait for a website. Each may hold a large
	// feed in memory.
	fetches chan struct{}
	// freshLogin is how old a login may be for changes to what protects accounts.
	freshLogin time.Duration
	routes     []string
}

type (
	publicHandler func(http.ResponseWriter, *http.Request) error
	userHandler   func(http.ResponseWriter, *http.Request, store.User) error
)

func New(d Deps) http.Handler {
	h, _ := build(d)
	return h
}

func build(d Deps) (http.Handler, *server) {
	s := &server{Deps: d, logins: make(chan struct{}, 4), oidcStarts: make(chan struct{}, 4), imports: make(chan struct{}, 2), fetches: make(chan struct{}, 4), freshLogin: recentLogin}
	mux := http.NewServeMux()
	public := func(route string, h publicHandler) {
		s.routes = append(s.routes, route)
		method, path, _ := strings.Cut(route, " ")
		mux.HandleFunc(method+" /api/v1"+path, func(w http.ResponseWriter, r *http.Request) {
			if err := h(w, r); err != nil {
				s.fail(w, r, err)
			}
		})
	}
	type check func(store.User, store.Session) error
	user := func(route string, h userHandler, checks ...check) {
		public(route, func(w http.ResponseWriter, r *http.Request) error {
			u, session, err := s.currentUser(r)
			if err != nil {
				return err
			}
			for _, c := range checks {
				if err := c(u, session); err != nil {
					return err
				}
			}
			return h(w, r, u)
		})
	}
	admin := func(u store.User, _ store.Session) error {
		if !u.IsAdmin {
			return errAdminOnly
		}
		return nil
	}
	// Someone who got hold of a session must not be able to stay for good.
	fresh := func(_ store.User, session store.Session) error {
		if time.Since(session.CreatedAt) > s.freshLogin {
			return errConfirm
		}
		return nil
	}

	public("GET /status", s.status)
	public("POST /setup", s.setup)
	public("POST /session", s.login)
	public("POST /session/second-step", s.secondStep)
	public("POST /session/passkey/start", s.startPasskeyLogin)
	public("POST /session/passkey", s.passkeyLogin)
	user("DELETE /session", s.logout)
	public("GET /auth/oidc/start", s.oidcStart)
	public("GET /auth/oidc/callback", s.oidcCallback)
	user("GET /me", s.me)
	user("GET /me/security", s.security)
	user("PUT /me/password", s.changePassword, fresh)
	user("POST /me/oidc", s.linkOIDC, fresh)
	user("DELETE /me/oidc", s.unlinkOIDC, fresh)
	user("POST /me/app", s.startApp, fresh)
	user("POST /me/app/confirm", s.confirmApp, fresh)
	user("DELETE /me/app", s.removeApp, fresh)
	user("POST /me/recovery-codes", s.newRecoveryCodes, fresh)
	user("POST /me/passkeys/start", s.startPasskey, fresh)
	user("POST /me/passkeys", s.addPasskey, fresh)
	user("DELETE /me/passkeys/{id}", s.removePasskey, fresh)
	user("DELETE /me/sessions", s.endOtherSessions)
	user("DELETE /me/sessions/{id}", s.endSession)
	user("PATCH /me/settings", s.updateSettings)
	user("GET /me/data", s.exportData)
	user("POST /me/data", s.importData)

	user("GET /users", s.listUsers, admin)
	user("POST /users", s.createUser, admin, fresh)
	user("PATCH /users/{id}", s.updateUser, admin, fresh)
	user("DELETE /users/{id}", s.deleteUser, admin, fresh)
	user("GET /admin/backups", s.listBackups, admin)
	user("POST /admin/backups", s.createBackup, admin)

	user("GET /folders", s.listFolders)
	user("POST /folders", s.createFolder)
	user("PATCH /folders/{id}", s.updateFolder)
	user("DELETE /folders/{id}", s.deleteFolder)

	user("GET /feeds", s.listFeeds)
	user("POST /feeds", s.createFeed)
	user("POST /feeds/discover", s.discoverFeeds)
	user("POST /feeds/refresh", s.refreshAll)
	user("PATCH /feeds/{id}", s.updateFeed)
	user("DELETE /feeds/{id}", s.deleteFeed)
	user("POST /feeds/{id}/refresh", s.refreshFeed)
	user("GET /feeds/{id}/icon", s.feedIcon)
	user("GET /opml", s.exportOPML)
	user("POST /opml", s.importOPML)

	user("GET /articles", s.listArticles)
	user("POST /articles/mark-read", s.markRead)
	user("POST /articles/mark-read/undo", s.undoMarkRead)
	user("GET /articles/{id}", s.getArticle)
	user("PATCH /articles/{id}", s.updateArticle)
	user("GET /changes", s.changes)
	user("GET /events", s.events)

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		s.fail(w, r, &apiError{http.StatusNotFound, "not_found", "There is no such API address."})
	})
	// Alive says that this process works; restarting it would not bring back a
	// database that is down. Ready says that it can also serve requests.
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	ready := func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := s.Store.Ping(ctx); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok\n"))
	}
	mux.HandleFunc("GET /readyz", ready)
	mux.HandleFunc("GET /healthz", ready)
	mux.Handle("/", webHandler(d.Web))

	csrf := http.NewCrossOriginProtection()
	if d.Config.BaseURL != nil {
		// Lets a proxy that rewrites the Host header still pass the check.
		if err := csrf.AddTrustedOrigin(d.Config.BaseURL.String()); err != nil {
			d.Log.Warn("base URL not usable for the cross-origin check", "error", err)
		}
	}
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.fail(w, r, &apiError{http.StatusForbidden, "cross_origin", "Requests from other websites are not allowed."})
	}))
	return s.recoverPanics(csrf.Handler(mux)), s
}

func (s *server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil && v != http.ErrAbortHandler {
				s.Log.Error("panic", "path", r.URL.Path, "value", v)
				panic(http.ErrAbortHandler)
			}
		}()
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		}
		next.ServeHTTP(w, r)
	})
}

type apiError struct {
	status  int
	code    string
	message string
}

func (e *apiError) Error() string { return e.message }

func (e *apiError) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]string{"code": e.code, "message": e.message})
}

func badRequest(msg string) error { return &apiError{http.StatusBadRequest, "bad_request", msg} }

var (
	errLoggedOut = &apiError{http.StatusUnauthorized, "logged_out", "Log in to continue."}
	errAdminOnly = &apiError{http.StatusForbidden, "admin_only", "Only an admin can do this."}
)

func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if e := s.explain(r, err); e != nil {
		writeJSON(w, e.status, map[string]any{"error": e})
	}
}

// explain turns an error into one for the client, or nil if the client left.
func (s *server) explain(r *http.Request, err error) (e *apiError) {
	var fetchErr *scheduler.FetchError
	var fileErr userdata.FileError
	switch {
	case errors.As(err, &e):
	case errors.Is(err, store.ErrNotFound):
		e = &apiError{http.StatusNotFound, "not_found", "Not found."}
	case errors.Is(err, store.ErrConflict):
		e = &apiError{http.StatusConflict, "already_exists", "That already exists."}
	case errors.Is(err, store.ErrLastAdmin):
		e = &apiError{http.StatusConflict, "last_admin", "This is the last active admin. Make someone else an admin first."}
	case errors.Is(err, store.ErrCycle):
		e = &apiError{http.StatusConflict, "folder_cycle", "A folder cannot be moved into itself."}
	case errors.Is(err, store.ErrBadCursor):
		e = &apiError{http.StatusBadRequest, "bad_cursor", "The cursor is not valid."}
	case errors.Is(err, store.ErrOldCursor):
		e = &apiError{http.StatusGone, "cursor_expired", "The cursor is too old. Start again without one."}
	case errors.As(err, &fileErr):
		e = &apiError{http.StatusBadRequest, "bad_file", sentence(err.Error())}
	case errors.Is(err, store.ErrBadSettings):
		e = &apiError{http.StatusBadRequest, "bad_settings", sentence(err.Error())}
	case errors.As(err, &fetchErr):
		e = &apiError{http.StatusUnprocessableEntity, "feed_unavailable", sentence(err.Error())}
	case r.Context().Err() != nil:
		return nil
	default:
		s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		e = &apiError{http.StatusInternalServerError, "internal", "Something went wrong on the server. Its log has the details."}
	}
	return e
}

func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + strings.TrimSuffix(s[1:], ".") + "."
}

func writeJSON(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v) // the only likely failure is a client that left
	return nil
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return badRequest("The request body is not valid: " + err.Error())
	}
	return nil
}

// optionalID tells a missing field from an explicit null.
type optionalID struct {
	set   bool
	value *int64
}

func (o *optionalID) UnmarshalJSON(b []byte) error {
	o.set = true
	return json.Unmarshal(b, &o.value)
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, store.ErrNotFound
	}
	return id, nil
}

// clientIP trusts X-Forwarded-For only as far as the chain of trusted proxies goes.
func (s *server) clientIP(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0 && s.trusted(host); i-- {
		hop := strings.TrimSpace(hops[i])
		if _, err := netip.ParseAddr(hop); err != nil {
			break
		}
		host = hop
	}
	return host
}

// clientNetwork is what failed logins are counted for. With IPv6, a single
// customer has a whole /64 network, so the address alone would mean nothing.
func (s *server) clientNetwork(r *http.Request) string {
	host := s.clientIP(r)
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	if ip = ip.Unmap(); ip.Is4() {
		return ip.String()
	}
	network, _ := ip.Prefix(64) // fails only for lengths that do not exist
	return network.String()
}

func (s *server) trusted(host string) bool {
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	for _, p := range s.Config.TrustedProxies {
		if p.Contains(addr.Unmap()) {
			return true
		}
	}
	return false
}

func (s *server) isHTTPS(r *http.Request) bool {
	if s.Config.BaseURL != nil {
		return s.Config.BaseURL.Scheme == "https"
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return r.TLS != nil || (s.trusted(host) && r.Header.Get("X-Forwarded-Proto") == "https")
}

// slowFetch bounds requests that wait for another website, in time and in number.
func (s *server) slowFetch(r *http.Request) (ctx context.Context, done func(), err error) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	release, err := takeSlot(r.WithContext(ctx), s.fetches)
	if err != nil {
		cancel()
		return nil, nil, &apiError{http.StatusServiceUnavailable, "busy", "The server is busy with other websites. Try again in a moment."}
	}
	return ctx, func() { release(); cancel() }, nil
}
