package feed

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"html"
	"net/url"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"
	"github.com/mmcdole/gofeed/atom"
	"github.com/mmcdole/gofeed/json"
)

const (
	maxItems      = 1000
	maxTitleRunes = 1000
)

type Parsed struct {
	Title, SiteURL string
	Items          []Item
}

type Item struct {
	GUID, URL, Title, Author string
	Published                time.Time // zero if unknown
	HTML                     string    // sanitised
	Text                     string    // plain text, whitespace collapsed
	ImageURL                 string
}

func parse(data []byte, contentType string, feedURL *url.URL) (out *Parsed, err error) {
	defer func() {
		if p := recover(); p != nil {
			out, err = nil, &friendly{"the feed could not be read", ErrNotFeed}
		}
	}()

	p := gofeed.NewParser()
	p.KeepOriginalFeed = true
	// gofeed's own content scan would pick up tracking pixels.
	p.RSSTranslator = &gofeed.DefaultRSSTranslator{DisableContentImageScan: true}
	src, err := p.Parse(bytes.NewReader(toUTF8(data, contentType)))
	if err != nil {
		return nil, ErrNotFeed
	}
	jsonFeed, _ := src.OriginalFeed().(*json.Feed)
	// Any JSON object parses, so require some sign that it is a feed.
	if jsonFeed != nil && !strings.Contains(jsonFeed.Version, "jsonfeed.org") && len(jsonFeed.Items) == 0 {
		return nil, ErrNotFeed
	}
	atomFeed, _ := src.OriginalFeed().(*atom.Feed)

	base := *feedURL
	base.User = nil // credentials must not leak into links
	site := resolve(&base, src.Link)
	out = &Parsed{
		Title:   truncate(plain(src.Title), maxTitleRunes),
		SiteURL: site,
	}
	siteBase := &base
	if u, err := url.Parse(site); err == nil && site != "" {
		siteBase = u
	}

	seen := map[string]bool{}
	for i, it := range src.Items {
		if len(out.Items) == maxItems {
			break
		}
		if it == nil {
			continue
		}
		item := Item{URL: resolve(siteBase, it.Link)}
		if g := strings.TrimSpace(it.GUID); item.URL == "" && (strings.HasPrefix(g, "http://") || strings.HasPrefix(g, "https://")) {
			item.URL = resolve(siteBase, g) // RSS allows a permalink in <guid> instead of <link>
		}
		contentBase := siteBase
		if u, err := url.Parse(item.URL); err == nil && item.URL != "" {
			contentBase = u
		}

		body := it.Content
		if strings.TrimSpace(body) == "" {
			body = it.Description
		}
		switch {
		case jsonFeed != nil && i < len(jsonFeed.Items):
			j := jsonFeed.Items[i]
			body = j.ContentHTML
			if body == "" {
				body = textToHTML(j.ContentText)
			}
			if body == "" {
				body = textToHTML(j.Summary)
			}
		case atomFeed != nil && i < len(atomFeed.Entries):
			if c := atomFeed.Entries[i].Content; c != nil && c.Type == "text" && it.Content != "" {
				body = textToHTML(it.Content)
			}
		}
		if strings.TrimSpace(body) == "" {
			body = textToHTML(mediaDescription(it))
		}

		var firstImage string
		item.HTML, firstImage = sanitise(body, contentBase)
		item.Text = textOf(item.HTML)
		item.ImageURL = itemImage(it, contentBase)
		if item.ImageURL == "" {
			item.ImageURL = firstImage
		}

		title := truncate(plain(it.Title), maxTitleRunes)
		item.GUID = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(it.GUID, "\uFFFD"), "\x00", ""))
		if item.GUID == "" {
			item.GUID = madeUpGUID(item.URL, title, item.Text)
		}
		if seen[item.GUID] {
			continue
		}
		seen[item.GUID] = true

		if title == "" {
			title = truncate(item.Text, 80)
		}
		if title == "" {
			title = truncate(item.URL, maxTitleRunes)
		}
		item.Title = title
		for _, a := range it.Authors {
			if a != nil {
				if item.Author = truncate(plain(a.Name), maxTitleRunes); item.Author != "" {
					break
				}
			}
		}
		if t := it.PublishedParsed; t != nil {
			item.Published = *t
		} else if t := it.UpdatedParsed; t != nil {
			item.Published = *t
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

// madeUpGUID is for articles that come without an id.
func madeUpGUID(address, title, text string) string {
	if address != "" {
		return address
	}
	sum := sha256.Sum256([]byte(title + "\x00" + text))
	return hex.EncodeToString(sum[:])
}

// resolve returns ref as an absolute http(s) URL, or "".
func resolve(base *url.URL, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	u = base.ResolveReference(u)
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

func itemImage(it *gofeed.Item, base *url.URL) string {
	if it.Image != nil {
		if u := resolve(base, it.Image.URL); u != "" {
			return u
		}
	}
	media := it.Extensions["media"]
	groups := []map[string]string{}
	for _, name := range []string{"thumbnail", "content"} {
		list := media[name]
		for _, g := range media["group"] {
			list = append(list[:len(list):len(list)], g.Children[name]...)
		}
		for _, e := range list {
			if name == "thumbnail" || e.Attrs["medium"] == "image" || strings.HasPrefix(e.Attrs["type"], "image/") {
				groups = append(groups, e.Attrs)
			}
		}
	}
	for _, attrs := range groups {
		if u := resolve(base, attrs["url"]); u != "" {
			return u
		}
	}
	for _, e := range it.Enclosures {
		if e != nil && strings.HasPrefix(e.Type, "image/") {
			if u := resolve(base, e.URL); u != "" {
				return u
			}
		}
	}
	return ""
}

// mediaDescription is where YouTube puts the text of a video.
func mediaDescription(it *gofeed.Item) string {
	for _, g := range it.Extensions["media"]["group"] {
		for _, d := range g.Children["description"] {
			return d.Value
		}
	}
	return ""
}

func textToHTML(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = html.EscapeString(strings.ReplaceAll(s, "\r\n", "\n"))
	s = strings.ReplaceAll(s, "\n\n", "</p><p>")
	return "<p>" + strings.ReplaceAll(s, "\n", "<br>") + "</p>"
}

func truncate(s string, n int) string {
	i := 0
	for pos := range s {
		if i == n {
			return strings.TrimSpace(s[:pos])
		}
		i++
	}
	return s
}
