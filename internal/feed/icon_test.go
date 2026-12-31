package feed

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestIcon(t *testing.T) {
	const (
		png  = "\x89PNG\r\n\x1a\n0000"
		png2 = "\x89PNG\r\n\x1a\n2222"
		ico  = "\x00\x00\x01\x00icon"
		svg  = "<?xml version=\"1.0\"?>\n<!-- hi --><svg xmlns=\"http://www.w3.org/2000/svg\"/>"
	)
	page := func(links string) string {
		return "<html><head><title>x</title>" + links + "</head><body><link rel=icon href=/late.png>"
	}
	for name, c := range map[string]struct {
		files map[string]string
		want  string // content, or "" for none
		mime  string
	}{
		"best size wins": {map[string]string{
			"/":        page(`<link rel="icon" sizes="16x16" href="/16.png"><link rel="shortcut icon" href="/old.ico"><link rel="ICON" sizes="32x32 48x48" href="img/48.png">`),
			"/16.png":  png2,
			"/old.ico": ico, "/img/48.png": png}, png, "image/png"},
		"next one if broken": {map[string]string{
			"/": page(`<link rel="icon" sizes="32x32" href="/gone.png"><link rel="apple-touch-icon" href="/touch.png">`), "/touch.png": png}, png, "image/png"},
		"svg":                 {map[string]string{"/": page(`<link rel="icon" href="/i.svg" type="image/svg+xml">`), "/i.svg": svg}, svg, "image/svg+xml"},
		"base":                {map[string]string{"/": page(`<base href="/deep/"><link rel="icon" href="i.png">`), "/deep/i.png": png}, png, "image/png"},
		"default place":       {map[string]string{"/": page(""), "/favicon.ico": ico}, ico, "image/x-icon"},
		"page missing":        {map[string]string{"/favicon.ico": ico}, ico, "image/x-icon"},
		"web page, not icon":  {map[string]string{"/": page(""), "/favicon.ico": page("<svg></svg>")}, "", ""},
		"mask icon only":      {map[string]string{"/": page(`<link rel="mask-icon" href="/m.svg">`), "/m.svg": svg}, "", ""},
		"too large":           {map[string]string{"/favicon.ico": ico + strings.Repeat("x", maxIconBytes)}, "", ""},
		"first base counts":   {map[string]string{"/": page(`<base href="/deep/"><base href="/other/"><link rel="icon" href="i.png">`), "/deep/i.png": png}, png, "image/png"},
		"links in body":       {map[string]string{"/": page(""), "/late.png": png}, "", ""},
		"data and script url": {map[string]string{"/": page(`<link rel="icon" href="data:image/png;base64,AA=="><link rel="icon" href="javascript:1">`)}, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
				body, ok := c.files[r.URL.Path]
				if !ok {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "text/html") // often wrong in practice
				w.Write([]byte(body))
			})
			icon, err := newFetcher().Icon(context.Background(), srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			if c.want == "" {
				if icon != nil {
					t.Fatalf("got %s %.40q", icon.ContentType, icon.Data)
				}
				return
			}
			if icon == nil || string(icon.Data) != c.want || icon.ContentType != c.mime {
				t.Fatalf("got %+v", icon)
			}
		})
	}
}

func TestIconStaysOffPrivateNetworks(t *testing.T) {
	hit := false
	inside := serve(t, func(w http.ResponseWriter, r *http.Request) { hit = true })
	outside := static(t, "text/html", []byte(`<link rel="icon" href="`+strings.Replace(inside.URL, "127.0.0.1", "127.0.0.2", 1)+`/i.png">`))
	f := New(Options{AllowPrivate: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}})
	if icon, err := f.Icon(context.Background(), outside.URL); icon != nil || err != nil || hit {
		t.Fatalf("icon %v, error %v, reached %v", icon, err, hit)
	}
	if _, err := f.Icon(context.Background(), "ftp://x"); !errors.Is(err, ErrBadURL) {
		t.Fatal(err)
	}
}
