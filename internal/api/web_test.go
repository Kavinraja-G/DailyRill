package api

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestWeb(t *testing.T) {
	t.Parallel()
	const script = "\n  start()\n"
	files := fstest.MapFS{}
	for name, body := range map[string]string{
		"index.html":              "<html><script>" + script + "</script></html>",
		"index.html.br":           "index-br",
		"favicon.svg":             "<svg/>",
		"_app/immutable/a.js":     "plain-js",
		"_app/immutable/a.js.br":  "br-js",
		"_app/immutable/a.js.gz":  "gz-js",
		"_app/immutable/b.css":    "plain-css",
		"_app/immutable/b.css.gz": "gz-css",
		"_app/version.json":       "{}",
	} {
		files[name] = &fstest.MapFile{Data: []byte(body)}
	}
	e := newEnv(t, func(d *Deps) { d.Web = files })
	get := func(method, path, accept string) *httptest.ResponseRecorder {
		return e.serve(req{method: method, path: "http://rss.test" + path, header: map[string]string{"Accept-Encoding": accept}})
	}
	const immutable = "public, max-age=31536000, immutable"
	index := string(files["index.html"].Data)
	for _, c := range []struct {
		path, accept            string
		status                  int
		body, ctype, enc, cache string
	}{
		{"/", "", 200, index, "text/html", "", "no-cache"},
		{"/index.html", "", 200, index, "text/html", "", "no-cache"},
		{"/feeds/12", "", 200, index, "text/html", "", "no-cache"},
		{"/_app", "", 200, index, "text/html", "", "no-cache"},
		{"/settings", "gzip, br", 200, "index-br", "text/html", "br", "no-cache"},
		{"/favicon.svg", "br", 200, "<svg/>", "image/svg+xml", "", "no-cache"},
		{"/_app/version.json", "", 200, "{}", "application/json", "", "no-cache"},
		{"/_app/immutable/a.js", "", 200, "plain-js", "text/javascript", "", immutable},
		{"/_app/immutable/a.js", "gzip, deflate, br", 200, "br-js", "text/javascript", "br", immutable},
		{"/_app/immutable/a.js", "gzip", 200, "gz-js", "text/javascript", "gzip", immutable},
		{"/_app/immutable/b.css", "br, gzip", 200, "gz-css", "text/css", "gzip", immutable},
		{"/_app/immutable/b.css", "br", 200, "plain-css", "text/css", "", immutable},
		{path: "/_app/immutable/gone.js", status: 404},
		{path: "/_app/gone", status: 404},
	} {
		w := get("GET", c.path, c.accept)
		h := w.Header()
		if w.Code != c.status {
			t.Errorf("%s: %d", c.path, w.Code)
			continue
		}
		if c.status != 200 {
			if strings.Contains(w.Body.String(), "<html>") || strings.Contains(h.Get("Cache-Control"), "immutable") {
				t.Errorf("%s: %v %s", c.path, h, w.Body)
			}
			continue
		}
		if w.Body.String() != c.body || !strings.HasPrefix(h.Get("Content-Type"), c.ctype) ||
			h.Get("Content-Encoding") != c.enc || h.Get("Cache-Control") != c.cache || h.Get("Vary") != "Accept-Encoding" {
			t.Errorf("%s (%s): %q %v", c.path, c.accept, w.Body, h)
		}
	}

	sum := sha256.Sum256([]byte(script))
	csp := get("GET", "/", "").Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self' 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"';") || strings.Contains(csp, "script-src 'self' 'unsafe") {
		t.Error("CSP:", csp)
	}
	if w := get("HEAD", "/", ""); w.Code != 200 || w.Body.Len() != 0 {
		t.Error("HEAD", w.Code)
	}
	if w := get("POST", "/", ""); w.Code != 405 {
		t.Error("POST", w.Code)
	}
	if w := get("GET", "/healthz", ""); w.Body.String() != "ok\n" {
		t.Error("healthz", w.Body)
	}

	for name, web := range map[string]fstest.MapFS{"none": nil, "no index": {}} {
		e := newEnv(t, func(d *Deps) {
			if web != nil {
				d.Web = web
			}
		})
		w := e.serve(req{method: "GET", path: "http://rss.test/"})
		if body, _ := io.ReadAll(w.Body); w.Code != 404 || !strings.Contains(string(body), "no web app") {
			t.Error(name, w.Code, string(body))
		}
	}
}
