package feed

import (
	"bytes"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var policy = func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowElements("p", "br", "hr", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "code", "kbd", "samp", "var",
		"em", "strong", "b", "i", "u", "s", "del", "ins", "sub", "sup", "small", "mark", "abbr", "cite", "q", "dfn", "time",
		"ul", "ol", "li", "dl", "dt", "dd", "table", "caption", "thead", "tbody", "tfoot", "tr", "th", "td", "colgroup", "col",
		"figure", "figcaption", "div", "span", "section", "article", "aside", "header", "footer", "details", "summary",
		"address", "ruby", "rt", "rp", "wbr")
	p.AllowURLSchemes("http", "https", "mailto")
	p.RequireParseableURLs(true)
	p.AllowRelativeURLs(false)
	number := regexp.MustCompile(`^[0-9]{1,5}%?$`)
	p.AllowAttrs("href").OnElements("a")
	p.AllowAttrs("rel").Matching(regexp.MustCompile(`^noopener noreferrer nofollow$`)).OnElements("a")
	p.AllowAttrs("target").Matching(regexp.MustCompile(`^_blank$`)).OnElements("a")
	p.AllowAttrs("title").OnElements("a", "abbr", "img")
	p.AllowAttrs("src", "alt").OnElements("img")
	p.AllowAttrs("loading").Matching(regexp.MustCompile(`^lazy$`)).OnElements("img")
	p.AllowAttrs("width", "height").Matching(number).OnElements("img", "video")
	p.AllowAttrs("src", "poster", "controls").OnElements("video")
	p.AllowAttrs("src", "controls").OnElements("audio")
	p.AllowAttrs("src", "type").OnElements("source")
	p.AllowAttrs("colspan", "rowspan").Matching(number).OnElements("th", "td")
	p.AllowAttrs("start").Matching(number).OnElements("ol")
	p.AllowAttrs("datetime").OnElements("time")
	p.SkipElementsContent("svg", "math", "template", "select", "textarea")
	return p
}()

var pixelStyle = regexp.MustCompile(`(?i)(?:^|;)\s*(width|height)\s*:\s*[01](?:px)?\s*(?:!important\s*)?(?:;|$)`)

// maxTree is the most HTML that is turned into a tree, which takes about a
// hundred times its size in memory. Hardly any article is longer. Those that are
// only get the policy, which works piece by piece and drops relative links.
const maxTree = 500_000

// sanitise makes URLs absolute, drops tracking pixels and applies the policy.
// It also returns the first remaining image.
func sanitise(src string, base *url.URL) (clean, firstImage string) {
	if strings.TrimSpace(src) == "" {
		return "", ""
	}
	if len(src) > maxTree {
		return strings.TrimSpace(policy.Sanitize(src)), ""
	}
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(src), body)
	if err != nil { // e.g. nesting too deep
		return strings.TrimSpace(policy.Sanitize(textToHTML(plain(src)))), ""
	}
	for _, n := range nodes {
		body.AppendChild(n)
	}

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if c.Type == html.ElementNode && c.Namespace == "" && !rewrite(c, base) {
				n.RemoveChild(c)
			} else {
				if c.DataAtom == atom.Img && firstImage == "" {
					firstImage = attr(c, "src")
				}
				walk(c)
			}
			c = next
		}
	}
	walk(body)

	var buf bytes.Buffer
	for c := body.FirstChild; c != nil; c = c.NextSibling {
		if html.Render(&buf, c) != nil {
			return "", ""
		}
	}
	return strings.TrimSpace(policy.Sanitize(buf.String())), firstImage
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val
		}
	}
	return ""
}

// rewrite fixes up one element and reports whether to keep it.
func rewrite(n *html.Node, base *url.URL) bool {
	if n.DataAtom == atom.Img && isPixel(n) {
		return false
	}
	attrs := n.Attr[:0]
	for _, a := range n.Attr {
		switch a.Key {
		case "rel", "target", "loading", "controls":
			continue
		case "src", "poster":
			if a.Val = resolve(base, a.Val); a.Val == "" {
				continue
			}
		case "href":
			if u, err := url.Parse(strings.TrimSpace(a.Val)); err == nil && u.Scheme != "mailto" {
				a.Val = resolve(base, a.Val)
			}
			if a.Val == "" {
				continue
			}
		}
		attrs = append(attrs, a)
	}
	n.Attr = attrs
	add := func(k, v string) { n.Attr = append(n.Attr, html.Attribute{Key: k, Val: v}) }
	switch n.DataAtom {
	case atom.A:
		if attr(n, "href") != "" {
			add("rel", "noopener noreferrer nofollow")
			add("target", "_blank")
		}
	case atom.Img:
		if attr(n, "src") == "" {
			return false
		}
		add("loading", "lazy")
	case atom.Video, atom.Audio:
		add("controls", "")
	}
	return true
}

func isPixel(n *html.Node) bool {
	tiny := func(v string) bool {
		v = strings.TrimSuffix(strings.TrimSpace(v), "px")
		return v == "0" || v == "1"
	}
	if tiny(attr(n, "width")) && tiny(attr(n, "height")) {
		return true
	}
	style := attr(n, "style")
	var dims []string
	for _, decl := range strings.Split(style, ";") {
		if m := pixelStyle.FindStringSubmatch(decl); m != nil {
			dims = append(dims, strings.ToLower(m[1]))
		}
	}
	return slices.Contains(dims, "width") && slices.Contains(dims, "height")
}

var inline = map[atom.Atom]bool{
	atom.A: true, atom.Abbr: true, atom.B: true, atom.Cite: true, atom.Code: true, atom.Em: true, atom.I: true,
	atom.Mark: true, atom.S: true, atom.Small: true, atom.Span: true, atom.Strong: true, atom.Sub: true,
	atom.Sup: true, atom.U: true, atom.Font: true, atom.Q: true, atom.Kbd: true, atom.Del: true, atom.Ins: true,
}

// plain turns a title-like value, which may hold markup or entities, into text.
// Unknown tags such as the one in "Vec<T>" are kept as written.
func plain(s string) string { return extractText(s, true) }

func textOf(clean string) string { return extractText(clean, false) }

func extractText(s string, keepUnknown bool) string {
	z := html.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	for {
		switch tt := z.Next(); tt {
		case html.ErrorToken:
			return strings.Join(strings.Fields(strings.ToValidUTF8(b.String(), "\uFFFD")), " ")
		case html.TextToken:
			b.Write(z.Text())
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			raw := string(z.Raw())
			name, _ := z.TagName()
			z.NextIsNotRawText()
			switch a := atom.Lookup(name); {
			case a == 0 && keepUnknown:
				b.WriteString(raw)
			case !inline[a]:
				b.WriteByte(' ')
			}
		}
	}
}

// Clean makes an article that did not come from a feed as safe as one that did.
// It returns false if that is not possible.
func (it *Item) Clean() (ok bool) {
	defer func() {
		if recover() != nil { // as in parse: this handles whatever people send
			ok = false
		}
	}()
	it.GUID = strings.TrimSpace(it.GUID)
	it.URL = resolve(&url.URL{}, it.URL)
	base, err := url.Parse(it.URL)
	if err != nil {
		return false
	}
	var firstImage string
	it.HTML, firstImage = sanitise(it.HTML, base)
	it.Text = textOf(it.HTML)
	if it.ImageURL = resolve(&url.URL{}, it.ImageURL); it.ImageURL == "" {
		it.ImageURL = firstImage
	}
	oneLine := func(s string) string { return truncate(strings.Join(strings.Fields(s), " "), maxTitleRunes) }
	it.Author = oneLine(it.Author)
	it.Title = oneLine(it.Title)
	if it.GUID == "" {
		if it.URL+it.Title+it.Text == "" {
			return false // nothing at all
		}
		it.GUID = madeUpGUID(it.URL, it.Title, it.Text)
	}
	if it.Title == "" {
		it.Title = truncate(it.Text, 80)
	}
	if it.Title == "" {
		it.Title = truncate(it.URL, maxTitleRunes)
	}
	return true
}

// CleanLink returns an absolute web address, or "" for anything else.
func CleanLink(s string) string { return resolve(&url.URL{}, s) }
