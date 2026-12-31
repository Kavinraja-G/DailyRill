package feed

import (
	"bytes"
	"cmp"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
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
		if t := imageType(r.body); t != "" && !r.cut {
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
func iconLinks(r *response) (out []string) {
	type link struct {
		href string
		rank int
	}
	var icons []link
	_, links := pageLinks(r, true)
	for _, a := range links {
		rel := strings.Fields(strings.ToLower(a["rel"]))
		switch {
		case slices.Contains(rel, "icon"):
			icons = append(icons, link{a["href"], iconRank(a["sizes"], a["type"], a["href"])})
		case slices.Contains(rel, "apple-touch-icon"), slices.Contains(rel, "apple-touch-icon-precomposed"):
			icons = append(icons, link{a["href"], 3})
		}
	}
	slices.SortStableFunc(icons, func(a, b link) int { return cmp.Compare(a.rank, b.rank) })
	for _, l := range icons {
		if !slices.Contains(out, l.href) {
			out = append(out, l.href)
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
