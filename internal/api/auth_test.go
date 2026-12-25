package api

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const login = `{"username":"root","password":"long enough password"}`
const badLogin = `{"username":"root","password":"wrong password!"}`

func behindProxy(d *Deps) {
	d.Config.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
}

func TestLoginThrottle(t *testing.T) {
	t.Parallel()
	e := newEnv(t, behindProxy)
	e.user("root", true)
	try := func(remote, forwarded, body string) *httptest.ResponseRecorder {
		return e.serve(req{method: "POST", path: "/session", body: body, remote: remote, header: map[string]string{"X-Forwarded-For": forwarded}})
	}
	expect := func(what string, w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status {
			t.Errorf("%s: %d, want %d: %s", what, w.Code, status, w.Body)
		}
	}
	for i := range 5 {
		// An untrusted peer cannot get a fresh count by naming another address.
		expect("guess", try("192.0.2.1:1000", "198.51.100."+string(rune('1'+i)), badLogin), 401)
	}
	w := try("192.0.2.1:2000", "198.51.100.99", login)
	expect("locked, even with the right password", w, 429)
	if n, _ := strconv.Atoi(w.Header().Get("Retry-After")); n < 25 || n > 30 { // some of it has passed
		t.Error("Retry-After", n)
	}
	expect("the name in capitals", try("192.0.2.1:1", "", strings.Replace(badLogin, "root", " ROOT ", 1)), 429)
	expect("another address is not locked out", try("192.0.2.2:1", "", login), 200)

	// Behind a trusted proxy the last hop it reports counts, not what the client claims before it.
	for range 5 {
		expect("proxied guess", try("10.0.0.1:1", "203.0.113.200, 198.51.100.7", badLogin), 401)
	}
	expect("same client, new claim", try("10.0.0.2:1", "203.0.113.201, 198.51.100.7", badLogin), 429)
	expect("another client", try("10.0.0.1:1", "198.51.100.8", login), 200)
}

// Ways to look like someone new with every guess.
func TestLoginThrottleHolds(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("root", true)
	const hidden = `\u0000` // the database leaves these out
	for name, guess := range map[string]func(i int) req{
		"hidden characters": func(i int) req {
			return req{remote: "192.0.2.1:1", body: strings.Replace(badLogin, "root", strings.Repeat(hidden, i)+"ro"+strings.Repeat(hidden, i)+"ot", 1)}
		},
		"spaces and hidden characters": func(i int) req {
			return req{remote: "192.0.2.2:1", body: strings.Replace(badLogin, "root", strings.Repeat(" "+hidden, i)+"root", 1)}
		},
		"one IPv6 network": func(i int) req {
			return req{remote: fmt.Sprintf("[2001:db8:1:2:%x::1]:1", i), body: badLogin}
		},
	} {
		got := map[int]int{}
		for i := range 20 {
			q := guess(i)
			q.method, q.path = "POST", "/session"
			got[e.serve(q).Code]++
		}
		if got[401] != 5 || got[429] != 15 {
			t.Errorf("%s: %v, but only 5 guesses may be checked", name, got)
		}
	}
	// Another customer is not locked out, nor is an IPv4 address in its IPv6 form.
	for _, remote := range []string{"[2001:db8:1:3::1]:1", "[::ffff:192.0.2.9]:1"} {
		if w := e.serve(req{method: "POST", path: "/session", body: login, remote: remote}); w.Code != 200 {
			t.Errorf("%s: %d %s", remote, w.Code, w.Body)
		}
	}
}

func TestParallelGuesses(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("root", true)
	const n = 40
	var wg sync.WaitGroup
	start := make(chan struct{})
	codes := make(chan int, n)
	for range n {
		wg.Go(func() {
			<-start
			codes <- e.serve(req{method: "POST", path: "/session", body: badLogin}).Code
		})
	}
	close(start)
	wg.Wait()
	close(codes)
	got := map[int]int{}
	for c := range codes {
		got[c]++
	}
	if got[401] != 5 || got[429] != n-5 {
		t.Errorf("%v: only 5 guesses may be checked", got)
	}
}

func TestCookiesAndSessions(t *testing.T) {
	t.Parallel()
	https := func(d *Deps) { d.Config.BaseURL = &url.URL{Scheme: "https", Host: "rss.example"} }
	plain := func(d *Deps) { d.Config.BaseURL = &url.URL{Scheme: "http", Host: "rss.example"} }
	for _, c := range []struct {
		name      string
		configure func(*Deps)
		remote    string
		proto     string
		tls       bool
		secure    bool
	}{
		{name: "plain"},
		{name: "tls", tls: true, secure: true},
		{name: "claimed https", proto: "https"},
		{name: "trusted proxy", configure: behindProxy, remote: "10.0.0.1:1", proto: "https", secure: true},
		{name: "untrusted proxy", configure: behindProxy, remote: "192.0.2.1:1", proto: "https"},
		{name: "https base url", configure: https, secure: true},
		{name: "http base url", configure: plain, tls: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			var conf []func(*Deps)
			if c.configure != nil {
				conf = append(conf, c.configure)
			}
			e := newEnv(t, conf...)
			e.user("root", true)
			r := httptest.NewRequest("POST", "/api/v1/session", strings.NewReader(login))
			if c.remote != "" {
				r.RemoteAddr = c.remote
			}
			if c.proto != "" {
				r.Header.Set("X-Forwarded-Proto", c.proto)
			}
			if c.tls {
				r.TLS = &tls.ConnectionState{}
			}
			w := httptest.NewRecorder()
			e.h.ServeHTTP(w, r)
			cookies := w.Result().Cookies()
			if w.Code != 200 || len(cookies) != 1 {
				t.Fatal(w.Code, w.Body)
			}
			k := cookies[0]
			if k.Secure != c.secure || !k.HttpOnly || k.SameSite != http.SameSiteLaxMode || k.Path != "/" || k.MaxAge <= 0 {
				t.Errorf("cookie %+v", k)
			}
		})
	}

	// Logging out and changing the password end sessions.
	e := newEnv(t)
	e.user("root", true)
	signIn := func() string {
		t.Helper()
		w := e.serve(req{method: "POST", path: "/session", body: login})
		if w.Code != 200 {
			t.Fatal(w.Body)
		}
		return w.Result().Cookies()[0].Value
	}
	one, two, three := signIn(), signIn(), signIn()
	e.call(one, "DELETE", "/session", "", 204)
	e.call(one, "GET", "/me", "", 401)
	e.call(two, "PUT", "/me/password", `{"new_password":"another long password"}`, 204)
	e.call(two, "GET", "/me", "", 200)
	e.call(three, "GET", "/me", "", 401)
}

func TestCrossOrigin(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(d *Deps) { d.Config.BaseURL = &url.URL{Scheme: "https", Host: "public.example"} })
	_, token := e.user("root", true)
	for _, c := range []struct {
		header map[string]string
		status int
	}{
		{map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{map[string]string{"Sec-Fetch-Site": "same-site"}, 403},
		{map[string]string{"Origin": "https://evil.example"}, 403},
		{map[string]string{"Origin": "null"}, 403},
		{map[string]string{"Sec-Fetch-Site": "same-origin"}, 201},
		{map[string]string{"Origin": "http://rss.test"}, 201},
		{map[string]string{"Origin": "https://public.example"}, 201}, // a proxy rewrote Host
		{nil, 201}, // not a browser
	} {
		w := e.serve(req{method: "POST", path: "/folders", body: `{"name":"x"}`, token: token, header: c.header})
		if w.Code != c.status || c.status == 403 && !strings.Contains(w.Body.String(), "cross_origin") {
			t.Errorf("%v: %d %s", c.header, w.Code, w.Body)
		}
	}
}

func TestSetupRace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var wg sync.WaitGroup
	codes := make(chan int, 10)
	for i := range 10 {
		wg.Go(func() {
			body := `{"username":"admin` + string(rune('0'+i)) + `","password":"long enough password"}`
			codes <- e.serve(req{method: "POST", path: "/setup", body: body}).Code
		})
	}
	wg.Wait()
	close(codes)
	got := map[int]int{}
	for c := range codes {
		got[c]++
	}
	users, err := e.d.Store.Users(ctx)
	e.check(err)
	if got[201] != 1 || got[409] != 9 || len(users) != 1 || !users[0].IsAdmin {
		t.Errorf("%v, %d users", got, len(users))
	}
}
