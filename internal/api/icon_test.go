package api

import (
	"fmt"
	"testing"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
)

func TestFeedIcon(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	u, token := e.user("ann", false)
	f, err := e.d.Store.CreateFeed(ctx, u.ID, "https://a.example/", "", nil)
	e.check(err)
	path := fmt.Sprintf("/feeds/%d/icon", f.ID)
	e.call(token, "GET", path, "", 404)
	svg := "<svg onload=\"alert(1)\"/>"
	e.check(e.d.Store.SaveIcon(ctx, f.ID, &feed.Icon{ContentType: "image/svg+xml", Data: []byte(svg)}, time.Now()))
	f, err = e.d.Store.Feed(ctx, u.ID, f.ID)
	e.check(err)
	for query, cache := range map[string]string{"?v=" + f.Icon: "private, max-age=31536000, immutable", "?v=old": "no-store", "": "no-store"} {
		w := e.serve(req{method: "GET", path: path + query, token: token})
		h := w.Header()
		if w.Code != 200 || w.Body.String() != svg || h.Get("Content-Type") != "image/svg+xml" || h.Get("Cache-Control") != cache ||
			h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != "default-src 'none'; frame-ancestors 'none'" {
			t.Errorf("%q: %d %v", query, w.Code, h)
		}
	}
}
