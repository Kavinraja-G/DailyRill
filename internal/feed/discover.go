package feed

import (
	"bytes"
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
	if p, err := parse(r.body, r.contentType, r.final); err == nil {
		if r.movedTo != "" {
			return []Candidate{{r.movedTo, p.Title}}, nil
		}
		return []Candidate{{u.String(), p.Title}}, nil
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
			if p, err := parse(pr.body, pr.contentType, pr.final); err == nil {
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
func alternates(r *response) []Candidate {
	var src io.Reader = bytes.NewReader(r.body)
	if decoded, err := charset.NewReader(src, r.contentType); err == nil {
		src = decoded
	}
	z := html.NewTokenizer(src)
	base := r.final
	baseSeen := false
	pageTitle := ""
	var links []Candidate // URL still unresolved, as <base> applies to the whole page
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		t := z.Token()
		a := map[string]string{}
		for _, at := range t.Attr {
			a[at.Key] = strings.TrimSpace(at.Val)
		}
		switch t.Data {
		case "title":
			if pageTitle == "" && z.Next() == html.TextToken {
				pageTitle = strings.Join(strings.Fields(string(z.Text())), " ")
			}
		case "base":
			if b, err := url.Parse(a["href"]); err == nil && !baseSeen && a["href"] != "" {
				base, baseSeen = r.final.ResolveReference(b), true
			}
		case "link":
			if !slices.Contains(strings.Fields(strings.ToLower(a["rel"])), "alternate") || a["href"] == "" {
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
			links = append(links, Candidate{a["href"], a["title"]})
		}
	}
	var out []Candidate
	for _, c := range links {
		c.URL = resolve(base, c.URL)
		if c.URL == "" || slices.ContainsFunc(out, func(o Candidate) bool { return o.URL == c.URL }) {
			continue
		}
		if c.Title == "" {
			c.Title = pageTitle
		}
		out = append(out, c)
	}
	return out
}
