package api

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
)

var inlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)

// webHandler serves the built web app. Unknown paths get index.html, because
// the app does its own routing.
func webHandler(files fs.FS) http.Handler {
	if files == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "This build has no web app. Run `make` to include it.", http.StatusNotFound)
		})
	}
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		return webHandler(nil)
	}
	// Allow exactly the start-up script the build produced, and no other inline script.
	scripts := "'self'"
	for _, m := range inlineScript.FindAllSubmatch(index, -1) {
		sum := sha256.Sum256(m[1])
		scripts += " 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	// Articles may show images and media from any site; nothing else may load.
	csp := "default-src 'self'; script-src " + scripts + "; style-src 'self' 'unsafe-inline'; img-src * data:; media-src *; " +
		"object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		info, err := fs.Stat(files, name)
		if err != nil || info.IsDir() {
			if strings.HasPrefix(name, "_app/") {
				w.Header().Set("Cache-Control", "no-store") // another version may have it
				http.NotFound(w, r)
				return
			}
			name = "index.html"
		}
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("Cache-Control", "no-cache")
		if strings.HasPrefix(name, "_app/immutable/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		served := name
		h.Add("Vary", "Accept-Encoding")
		for _, enc := range []struct{ name, ext string }{{"br", ".br"}, {"gzip", ".gz"}} {
			if strings.Contains(r.Header.Get("Accept-Encoding"), enc.name) {
				if _, err := fs.Stat(files, name+enc.ext); err == nil {
					h.Set("Content-Encoding", enc.name)
					served += enc.ext
					break
				}
			}
		}
		f, err := files.Open(served)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		// Named after the original file, so the content type is not that of the .br file.
		info, err = f.Stat()
		if err != nil {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, path.Base(name), info.ModTime(), f.(io.ReadSeeker))
	})
}
