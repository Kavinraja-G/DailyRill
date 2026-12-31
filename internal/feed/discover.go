package feed

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"net/url"
	"slices"
	"strings"
	"sync"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

type Candidate struct{ URL, Title string }

var commonPaths = []string{"/feed", "/rss", "/rss.xml", "/atom.xml", "/feed.xml", "/index.xml"}

// Discover finds the feeds at or advertised by an address.
func (f *Fetcher) Discover(ctx context.Context, address string) ([]Candidate, error) {
	u, err := normalizeURL(address)
	if err != nil {
		return nil, err
	}
	r, err := f.get(ctx, u, "", "")
	if err != nil {
		return nil, err
	}
	if p, err := f.parse(ctx, r); err == nil {
		if r.movedTo != "" {
			return []Candidate{{r.movedTo, p.Title}}, nil
		}
		return []Candidate{{u.String(), p.Title}}, nil
	}
	if r.cut {
		return nil, ErrTooLarge
	}
	if found := alternates(r); len(found) > 0 {
		return found, nil
	}

	results := make([]*Candidate, len(commonPaths))
	slots := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for i, path := range commonPaths {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			probe := &url.URL{Scheme: r.final.Scheme, User: r.final.User, Host: r.final.Host, Path: path}
			pr, err := f.get(ctx, probe, "", "")
			if err != nil {
				return
			}
			if p, err := f.parse(ctx, pr); err == nil {
				results[i] = &Candidate{pr.final.String(), p.Title}
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, networkError(err)
	}
	var found []Candidate
	for _, c := range results {
		if c != nil && !slices.ContainsFunc(found, func(o Candidate) bool { return o.URL == c.URL }) {
			found = append(found, *c)
		}
	}
	if len(found) == 0 {
		return nil, ErrNotFeed
	}
	return found, nil
}

// alternates reads the <link rel="alternate"> feed links of an HTML page.
func alternates(r *response) (out []Candidate) {
	title, links := pageLinks(r, false)
	for _, a := range links {
		if !slices.Contains(strings.Fields(strings.ToLower(a["rel"])), "alternate") {
			continue
		}
		switch strings.ToLower(a["type"]) {
		case "application/rss+xml", "application/atom+xml", "application/feed+json":
		case "application/json":
			// WordPress advertises its REST API this way.
			if strings.Contains(a["href"], "wp-json") {
				continue
			}
		default:
			continue
		}
		if !slices.ContainsFunc(out, func(o Candidate) bool { return o.URL == a["href"] }) {
			out = append(out, Candidate{a["href"], cmp.Or(a["title"], title)})
		}
	}
	return out
}

// pageLinks returns the title of an HTML page and the attributes of its <link>
// elements, with "href" as an absolute address.
func pageLinks(r *response, headOnly bool) (title string, links []map[string]string) {
	var src io.Reader = bytes.NewReader(r.body)
	if decoded, err := charset.NewReader(src, r.contentType); err == nil {
		src = decoded
	}
	z := html.NewTokenizer(src)
	base := r.final
	baseSeen := false
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		t := z.Token()
		if headOnly && t.Data == "body" {
			break
		}
		a := map[string]string{}
		for _, at := range t.Attr {
			a[at.Key] = strings.TrimSpace(at.Val)
		}
		switch t.Data {
		case "title":
			if title == "" && z.Next() == html.TextToken {
				title = strings.Join(strings.Fields(string(z.Text())), " ")
			}
		case "base":
			if b, err := url.Parse(a["href"]); err == nil && !baseSeen && a["href"] != "" {
				base, baseSeen = r.final.ResolveReference(b), true
			}
		case "link":
			links = append(links, a)
		}
	}
	// Only now, as <base> applies to the whole page.
	return title, slices.DeleteFunc(links, func(a map[string]string) bool {
		a["href"] = resolve(base, a["href"])
		return a["href"] == ""
	})
}
