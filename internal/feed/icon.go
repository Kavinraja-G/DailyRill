package feed

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const (
	maxIconBytes = 200 << 10
	maxIconTries = 4
)

type Icon struct {
	ContentType string
	Data        []byte
}

// Icon finds the small picture a website uses for its browser tab. It returns
// nil without an error if the site has none that can be used.
func (f *Fetcher) Icon(ctx context.Context, site string) (*Icon, error) {
	u, err := normalizeURL(site)
	if err != nil {
		return nil, err
	}
	var links []string
	page, err := f.get(ctx, u, "", "")
	if err == nil {
		links = iconLinks(page)
		u = page.final
	}
	// Browsers look here even if the page does not mention it.
	links = append(links, (&url.URL{Scheme: u.Scheme, User: u.User, Host: u.Host, Path: "/favicon.ico"}).String())

	small := *f
	small.opts.MaxBytes = maxIconBytes
	for _, link := range links[:min(len(links), maxIconTries)] {
		target, err := normalizeURL(link)
		if err != nil {
			continue
		}
		r, err := small.get(ctx, target, "", "")
		if err != nil {
			if ctx.Err() != nil {
				return nil, networkError(ctx.Err())
			}
			continue
		}
		if t := imageType(r.body); t != "" {
			return &Icon{t, r.body}, nil
		}
	}
	return nil, nil
}

// imageType looks at the content itself, because many sites answer a missing
// icon with a web page. It returns "" for anything that is not a usable picture.
func imageType(b []byte) string {
	switch t := http.DetectContentType(b); t {
	case "image/png", "image/gif", "image/jpeg", "image/webp", "image/x-icon":
		return t
	}
	z := html.NewTokenizer(bytes.NewReader(b))
	for {
		switch z.Next() {
		case html.StartTagToken, html.SelfClosingTagToken:
			if name, _ := z.TagName(); string(name) == "svg" {
				return "image/svg+xml"
			}
			return ""
		case html.ErrorToken:
			return ""
		}
	}
}

// iconLinks returns the icons a page offers, best first for a size of about 20
// pixels on a sharp screen.
func iconLinks(r *response) []string {
	var src io.Reader = bytes.NewReader(r.body)
	if decoded, err := charset.NewReader(src, r.contentType); err == nil {
		src = decoded
	}
	type link struct {
		href string
		rank int
	}
	var links []link
	base := r.final
	z := html.NewTokenizer(src)
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		t := z.Token()
		if t.Data == "body" {
			break
		}
		a := map[string]string{}
		for _, at := range t.Attr {
			a[at.Key] = strings.TrimSpace(at.Val)
		}
		if t.Data == "base" {
			if b, err := url.Parse(a["href"]); err == nil && a["href"] != "" {
				base = r.final.ResolveReference(b)
			}
		}
		if t.Data != "link" || a["href"] == "" {
			continue
		}
		rel := strings.Fields(strings.ToLower(a["rel"]))
		switch {
		case slices.Contains(rel, "icon"):
			links = append(links, link{a["href"], iconRank(a["sizes"], a["type"], a["href"])})
		case slices.Contains(rel, "apple-touch-icon"), slices.Contains(rel, "apple-touch-icon-precomposed"):
			links = append(links, link{a["href"], 3})
		}
	}
	slices.SortStableFunc(links, func(a, b link) int { return cmp.Compare(a.rank, b.rank) })
	var out []string
	for _, l := range links {
		if href := resolve(base, l.href); href != "" && !slices.Contains(out, href) {
			out = append(out, href)
		}
	}
	return out
}

// iconRank is lower for better icons.
func iconRank(sizes, mime, href string) int {
	side := 0
	for _, s := range strings.Fields(strings.ToLower(sizes)) {
		w, _, _ := strings.Cut(s, "x")
		if n, _ := strconv.Atoi(w); n > side {
			side = n
		}
	}
	switch {
	case side >= 32 && side <= 128:
		return 0
	case strings.Contains(mime, "svg") || strings.HasSuffix(strings.ToLower(href), ".svg"):
		return 1
	case side > 128:
		return 2
	case side == 0:
		return 4
	}
	return 5
}
