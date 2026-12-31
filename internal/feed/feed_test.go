package feed

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

var loopback = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}

const rss = `<?xml version="1.0"?><rss version="2.0"><channel><title>T &amp;amp; Co</title><link>/site/</link>
<item><title>One</title><link>a/1</link><description>short</description></item></channel></rss>`

func newFetcher() *Fetcher { return New(Options{AllowPrivate: loopback}) }

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func static(t *testing.T, contentType string, body []byte) *httptest.Server {
	return serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.Write(body)
	})
}

func parseString(t *testing.T, s string) *Parsed {
	t.Helper()
	base, _ := url.Parse("https://user:secret@example.com/feed")
	p, err := parse([]byte(s), "", base)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRedirects(t *testing.T) {
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/301":
			http.Redirect(w, r, "/308", 301)
		case "/308":
			http.Redirect(w, r, "/feed", 308)
		case "/mixed":
			http.Redirect(w, r, "/302", 301)
		case "/302":
			http.Redirect(w, r, "/feed", 302)
		case "/loop":
			http.Redirect(w, r, "/loop", 302)
		case "/scheme":
			http.Redirect(w, r, "file:///etc/passwd", 302)
		default:
			io.WriteString(w, rss)
		}
	})
	f := newFetcher()
	for path, want := range map[string]string{"/301": s.URL + "/feed", "/mixed": "", "/302": "", "/feed": ""} {
		res, err := f.Fetch(context.Background(), Request{URL: s.URL + path})
		if err != nil || res.MovedTo != want {
			t.Errorf("%s: MovedTo=%v err=%v, want %q", path, res, err, want)
		}
	}
	for _, path := range []string{"/loop", "/scheme"} {
		if _, err := f.Fetch(context.Background(), Request{URL: s.URL + path}); err == nil {
			t.Errorf("%s: no error", path)
		}
	}
}

func TestConditionalAndStatus(t *testing.T) {
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/404" {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(404)
			return
		}
		if u, p, _ := r.BasicAuth(); r.URL.Path == "/auth" && (u != "bob" || p != "hunter2") {
			w.WriteHeader(401)
			return
		}
		if r.Header.Get("If-None-Match") == `"v1"` && r.Header.Get("If-Modified-Since") == "yesterday" {
			w.WriteHeader(304)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		io.WriteString(w, rss)
	})
	f := newFetcher()
	res, err := f.Fetch(context.Background(), Request{URL: s.URL})
	if err != nil || res.ETag != `"v1"` || res.Feed == nil {
		t.Fatal(res, err)
	}
	res, err = f.Fetch(context.Background(), Request{URL: s.URL, ETag: `"v1"`, LastModified: "yesterday"})
	if err != nil || !res.NotModified || res.Feed != nil || res.ETag != `"v1"` {
		t.Fatal(res, err)
	}
	_, err = f.Fetch(context.Background(), Request{URL: s.URL + "/404"})
	var se *StatusError
	if !errors.As(err, &se) || se.RetryAfter != time.Minute || err.Error() != "the site answered 404 Not Found" {
		t.Fatal(err)
	}
	withAuth := strings.Replace(s.URL, "://", "://bob:hunter2@", 1)
	if _, err := f.Fetch(context.Background(), Request{URL: withAuth + "/auth"}); err != nil {
		t.Fatal(err)
	}
}

func TestErrorsHideCredentials(t *testing.T) {
	f := newFetcher()
	for _, u := range []string{"http://bob:hunter2@127.0.0.1:1/", "http://bob:hunter2@[::1]:1/", "ftp://bob:hunter2@x/", "http://bob:hunter2@x:bad/"} {
		_, err := f.Fetch(context.Background(), Request{URL: u})
		if err == nil || strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "bob") {
			t.Errorf("%s: %v", u, err)
		}
	}
}

func TestBadURL(t *testing.T) {
	for _, u := range []string{"", "ftp://x/", "file:///etc/passwd", "javascript:alert(1)", "http://"} {
		if _, err := newFetcher().Fetch(context.Background(), Request{URL: u}); !errors.Is(err, ErrBadURL) {
			t.Errorf("%q: %v", u, err)
		}
	}
	if u, err := normalizeURL("example.com:8080/x#y"); err != nil || u.String() != "https://example.com:8080/x" {
		t.Error(u, err)
	}
}

func TestTimeout(t *testing.T) {
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	f := New(Options{AllowPrivate: loopback, Timeout: 100 * time.Millisecond})
	_, err := f.Fetch(context.Background(), Request{URL: s.URL})
	if !errors.Is(err, context.DeadlineExceeded) || err.Error() != "the site took too long to answer" {
		t.Fatal(err)
	}
}

func TestSizeLimits(t *testing.T) {
	var bomb bytes.Buffer
	zw := gzip.NewWriter(&bomb)
	zw.Write(bytes.Repeat([]byte{' '}, 5<<20))
	zw.Close()
	var ok bytes.Buffer
	zw = gzip.NewWriter(&ok)
	io.WriteString(zw, rss)
	zw.Close()

	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			w.Write(make([]byte, 1<<20+1))
		case "/bomb":
			w.Header().Set("Content-Encoding", "gzip")
			w.Write(bomb.Bytes())
		default:
			w.Header().Set("Content-Encoding", "gzip")
			w.Write(ok.Bytes())
		}
	})
	f := New(Options{AllowPrivate: loopback, MaxBytes: 1 << 20})
	for _, p := range []string{"/big", "/bomb"} {
		if _, err := f.Fetch(context.Background(), Request{URL: s.URL + p}); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", p, err)
		}
	}
	res, err := f.Fetch(context.Background(), Request{URL: s.URL + "/ok"})
	if err != nil || len(res.Feed.Items) != 1 {
		t.Fatal(res, err)
	}
}

func TestBlockedAddresses(t *testing.T) {
	for _, a := range []string{"127.0.0.1", "10.1.2.3", "172.31.0.1", "192.168.1.1", "169.254.169.254", "0.1.2.3", "100.64.0.1",
		"192.0.0.8", "198.19.0.1", "224.0.0.1", "240.0.0.1", "255.255.255.255", "::", "::1", "fe80::1%en0", "fd00::1", "ff02::1",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "64:ff9b::7f00:1", "64:ff9b::a9fe:a9fe", "2002:7f00:1::", "::127.0.0.1"} {
		if !blocked(netip.MustParseAddr(a), nil) {
			t.Errorf("%s allowed", a)
		}
	}
	for _, a := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111", "64:ff9b::808:808", "::ffff:8.8.8.8"} {
		if blocked(netip.MustParseAddr(a), nil) {
			t.Errorf("%s blocked", a)
		}
	}
	if blocked(netip.MustParseAddr("::ffff:127.0.0.1"), loopback) {
		t.Error("AllowPrivate ignored")
	}

	var hits atomic.Int32
	target := static(t, "text/xml", []byte(rss))
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "http://10.0.0.1/", 302)
	})
	ctx := context.Background()
	strict := New(Options{})
	for _, u := range []string{target.URL, "http://[::ffff:127.0.0.1]:80/", "http://localhost:1/", "http://[::1]/"} {
		if _, err := strict.Fetch(ctx, Request{URL: u}); !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("%s: %v", u, err)
		}
	}
	if _, err := newFetcher().Fetch(ctx, Request{URL: s.URL}); !errors.Is(err, ErrBlockedAddress) || hits.Load() != 1 {
		t.Error("redirect to private address:", err)
	}
	if _, err := strict.Discover(ctx, target.URL); !errors.Is(err, ErrBlockedAddress) {
		t.Error(err)
	}
}

func TestEncodings(t *testing.T) {
	doc := func(decl, title string) string {
		return `<?xml version="1.0"` + decl + `?><rss version="2.0"><channel><title>` + title + `</title></channel></rss>`
	}
	enc := func(c *charmap.Charmap, s string) []byte {
		b, err := c.NewEncoder().Bytes([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	utf16, _ := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(doc(` encoding="utf-16"`, "Привет")))
	cases := map[string]struct {
		ct   string
		body []byte
		want string
	}{
		"decl 1251":    {"text/xml", enc(charmap.Windows1251, doc(` encoding="windows-1251"`, "Привет")), "Привет"},
		"header 1251":  {"text/xml; charset=windows-1251", enc(charmap.Windows1251, doc("", "Привет")), "Привет"},
		"latin1":       {"text/xml", enc(charmap.ISO8859_1, doc(` encoding="ISO-8859-1"`, "Café")), "Café"},
		"unlabelled":   {"text/xml", enc(charmap.Windows1252, doc("", "Café")), "Café"},
		"lying label":  {"text/xml; charset=iso-8859-1", []byte(doc("", "Café")), "Café"},
		"bom, space":   {"text/xml", []byte("\uFEFF\n\n  " + doc(` encoding="UTF-8"`, "Ok")), "Ok"},
		"control char": {"text/xml", []byte(doc("", "O\x00\x0bk")), "Ok"},
		"utf16":        {"text/xml", utf16, "Привет"},
	}
	for name, c := range cases {
		s := static(t, c.ct, c.body)
		res, err := newFetcher().Fetch(context.Background(), Request{URL: s.URL})
		if err != nil || res.Feed.Title != c.want {
			t.Errorf("%s: %+v %v", name, res, err)
		}
	}
}

func TestMaliciousHTML(t *testing.T) {
	const evil = `<p class="x" id="y" style="color:red" onclick="a()">Hi <script>alert(1)</script><style>p{}</style></p>
<img src="/i.png" onerror="alert(1)" alt="a" width="10" height="10"><img src="https://t.example/p.gif" width="1" height="1">
<img src="https://t.example/q.gif" style="width:1px; height:1px"><img src="data:image/png;base64,AAAA"><img src="javascript:alert(1)">
<a href="javascript:alert(1)">j</a><a href=" JaVaScRiPt:alert(1)">k</a><a href="data:text/html,x">d</a><a href="rel" rel="opener" target="_top">r</a>
<svg><script>alert(1)</script><a href="https://x">svgtext</a></svg><math><mi>m</mi></math><iframe src="https://x">frame</iframe>
<form action="/p"><input name="a"><button formaction="javascript:1">b</button></form><object data="x"></object><embed src="x">
<video src="/v.mp4" autoplay poster="javascript:1"></video><audio><source src="data:audio/x,1"></audio><base href="https://evil/"><meta http-equiv="refresh" content="0">`
	p := parseString(t, `<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel><link>https://example.com/</link>
<item><title><![CDATA[<b>A</b> &amp; Vec<T> <img src=x onerror=1>]]></title><link>/post/</link><author>a@b.c (Ann &amp; Bo)</author>
<description>summary</description><content:encoded><![CDATA[`+evil+`]]></content:encoded></item></channel></rss>`)
	it := p.Items[0]
	low := strings.ToLower(it.HTML)
	for _, bad := range []string{"script", "alert", "onerror", "onclick", "data:", "<svg", "<math", "iframe", "frame", "<form", "<input",
		"<button", "object", "embed", "class=", "id=", "style", "autoplay", "poster", "t.example", "secret", "<base", "<meta", "svgtext"} {
		if strings.Contains(low, bad) {
			t.Errorf("%q survived in %s", bad, it.HTML)
		}
	}
	for _, good := range []string{`src="https://example.com/i.png"`, `loading="lazy"`, `alt="a"`, `width="10"`,
		`href="https://example.com/post/rel" rel="noopener noreferrer nofollow" target="_blank"`, `src="https://example.com/v.mp4"`} {
		if !strings.Contains(it.HTML, good) {
			t.Errorf("%q missing from %s", good, it.HTML)
		}
	}
	if it.Title != "A & Vec<T>" || it.URL != "https://example.com/post/" || it.ImageURL != "https://example.com/i.png" || it.Author != "Ann & Bo" {
		t.Errorf("%+v", it)
	}
}

func TestItemFallbacks(t *testing.T) {
	long := strings.Repeat("ж", 2000)
	p := parseString(t, `<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/"><channel>
<item><link>https://e.com/1</link></item>
<item><link>https://e.com/1</link><title>dup</title></item>
<item><description>&lt;p&gt;`+long+`&lt;/p&gt;</description></item>
<item><title>`+long+`</title><media:thumbnail url="https://e.com/t.jpg"/><link>javascript:alert(1)</link></item>
<item><guid>g</guid><enclosure url="/e.jpg" type="image/jpeg" length="1"/><pubDate>Mon, 02 Jan 2006 15:04:05 GMT</pubDate></item>
</channel></rss>`)
	if len(p.Items) != 5 {
		t.Fatal(len(p.Items))
	}
	a, b, c, d := p.Items[0], p.Items[2], p.Items[3], p.Items[4]
	if a.Title != "https://e.com/1" || !a.Published.IsZero() {
		t.Errorf("%+v", a)
	}
	if len(b.GUID) != 64 || len([]rune(b.Title)) != 80 {
		t.Errorf("%q %d", b.GUID, len([]rune(b.Title)))
	}
	if c.URL != "" || c.ImageURL != "https://e.com/t.jpg" || len([]rune(c.Title)) != 1000 {
		t.Errorf("%+v", c.ImageURL)
	}
	if d.GUID != "g" || d.ImageURL != "https://example.com/e.jpg" || d.Published.Year() != 2006 {
		t.Errorf("%+v", d)
	}

	var many strings.Builder
	for i := range 1100 {
		fmt.Fprintf(&many, "<item><guid>%d</guid></item>", i)
	}
	if n := len(parseString(t, `<rss version="2.0"><channel>`+many.String()+`</channel></rss>`).Items); n != 1000 {
		t.Error(n)
	}
}

// Without ids, the link tells articles apart, unless several have the same.
func TestSharedLinks(t *testing.T) {
	t.Parallel()
	read := func(items string) (out []string) {
		for _, it := range parseString(t, `<rss version="2.0"><channel>`+items+`</channel></rss>`).Items {
			out = append(out, it.GUID)
		}
		return out
	}
	const (
		monday  = `<item><title>Monday &amp; more</title><link>https://e.com/status</link></item>`
		tuesday = `<item><title>Tuesday</title><link>https://e.com/status</link></item>`
		alone   = `<item><title>Alone</title><link>https://e.com/alone</link></item>`
		withID  = `<item><title>Has an id</title><guid>7</guid><link>https://e.com/alone</link></item>`
	)
	all := read(tuesday + monday + tuesday + alone + withID)
	want := []string{SharedLinkGUID("https://e.com/status", "Tuesday"), SharedLinkGUID("https://e.com/status", "Monday & more"), "https://e.com/alone", "7"}
	if !slices.Equal(all, want) {
		t.Errorf("got  %q\nwant %q", all, want)
	}
	if again := read(monday + alone + tuesday); !slices.Equal(again, []string{want[1], want[2], want[0]}) {
		t.Errorf("in another order: %q", again)
	}
	if twice := read(alone + alone); !slices.Equal(twice, []string{"https://e.com/alone"}) {
		t.Errorf("one article listed twice: %q", twice)
	}
	untitled := read(`<item><description>a</description><link>https://e.com/x</link></item><item><description>b</description><link>https://e.com/x</link></item>`)
	if len(untitled) != 2 {
		t.Errorf("without titles: %q", untitled)
	}
}

// The start of a feed is enough if it lists the newest articles first.
func TestStartOfLargeFeed(t *testing.T) {
	t.Parallel()
	const limit = 1 << 20
	filler := strings.Repeat("word жж ", 200)
	items := func(entry, date, text string, day func(i int) int) string {
		var b strings.Builder
		tag := func(name, value string) string { return "<" + name + ">" + value + "</" + name + ">" }
		for i := 0; b.Len() < 2*limit; i++ {
			at := time.Date(2020, 1, 1+day(i), 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
			b.WriteString(tag(entry, tag("title", fmt.Sprint(i))+tag(date, at)+tag(text, "<![CDATA[</item> "+filler+"]]>")))
		}
		return b.String()
	}
	newest, oldest := func(i int) int { return -i }, func(i int) int { return i }
	pinned := func(i int) int { return -i - 5000*max(0, 1-i) } // an old one stays at the top
	zipped := func(s string) string {
		var b bytes.Buffer
		zw := gzip.NewWriter(&b)
		io.WriteString(zw, s)
		zw.Close()
		return b.String()
	}
	const rssHead = `<?xml version="1.0"?><rss version="2.0"><channel><title>T</title>`
	const atomHead = `<feed xmlns="http://www.w3.org/2005/Atom"><title>T</title>`
	const rdfHead = `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/" xmlns:dc="http://purl.org/dc/elements/1.1/"><channel><title>T</title></channel>`
	utf16, _ := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().String(rssHead + items("item", "pubDate", "description", newest))
	for name, c := range map[string]struct {
		body string
		ok   bool
	}{
		"rss":          {rssHead + items("item", "pubDate", "description", newest), true},
		"gzip":         {zipped(rssHead + items("item", "pubDate", "description", newest)), true},
		"utf-16":       {utf16, true},
		"atom":         {atomHead + items("entry", "updated", "summary", newest), true},
		"rdf":          {rdfHead + items("item", "dc:date", "description", newest), true},
		"pinned":       {rssHead + items("item", "pubDate", "description", pinned), true},
		"oldest first": {rssHead + items("item", "pubDate", "description", oldest), false},
		"one article":  {rssHead + "<item><title>" + strings.Repeat("x", 2*limit) + "</title></item></channel></rss>", false},
		"json":         {`{"version":"https://jsonfeed.org/version/1.1","items":[{"id":"1","content_text":"` + strings.Repeat("x", 2*limit) + `"}]}`, false},
		"web page":     {`<html><head><link rel="alternate" type="application/rss+xml" href="/feed"></head><body>` + strings.Repeat("<p>x</p>", limit), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := static(t, "text/xml", []byte(c.body))
			f := New(Options{AllowPrivate: loopback, MaxBytes: limit})
			res, err := f.Fetch(context.Background(), Request{URL: s.URL})
			if !c.ok {
				if !errors.Is(err, ErrTooLarge) {
					t.Errorf("got %v", err)
				}
				if _, err := f.Discover(context.Background(), s.URL); !errors.Is(err, ErrTooLarge) {
					t.Errorf("looking for feeds: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if n := len(res.Feed.Items); res.Feed.Title != "T" || n < 100 || n >= 1000 || res.Feed.Items[n-1].Title != fmt.Sprint(n-1) ||
				!strings.HasSuffix(res.Feed.Items[n-1].Text, "жж") {
				t.Errorf("%d articles, the last is %.200q", n, res.Feed.Items[n-1])
			}
		})
	}
}

func TestOtherFormats(t *testing.T) {
	p := parseString(t, `{"version":"https://jsonfeed.org/version/1.1","title":"J","items":[{"id":"1","content_text":"a <script> b"}]}`)
	if p.Items[0].HTML != "<p>a &lt;script&gt; b</p>" || p.Items[0].Text != "a <script> b" {
		t.Errorf("%+v", p.Items[0])
	}
	p = parseString(t, `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:media="http://search.yahoo.com/mrss/"><title>Y</title>
<entry><id>v</id><title>V</title><link rel="alternate" href="https://y.example/v"/><media:group><media:description>about</media:description>
<media:thumbnail url="https://y.example/t.jpg"/></media:group></entry></feed>`)
	if p.Items[0].Text != "about" || p.Items[0].ImageURL != "https://y.example/t.jpg" {
		t.Errorf("%+v", p.Items[0])
	}
	for _, s := range []string{`{"a":1}`, `<html><body>no</body></html>`, ``, `<rss`} {
		base, _ := url.Parse("https://e.com/")
		if _, err := parse([]byte(s), "", base); !errors.Is(err, ErrNotFeed) {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func TestDiscover(t *testing.T) {
	var active, peak atomic.Int32
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			io.WriteString(w, `<html><head><title>Page</title><base href="/b/"><link rel="Alternate" type="application/atom+xml" href="atom" title="A">
<link rel="alternate" type="application/rss+xml" href="/r"><link rel="alternate" type="application/rss+xml" href="/r">
<link rel="alternate" type="application/json" href="/wp-json/x"><link rel="stylesheet" href="s.css"></head></html>`)
		case "/direct":
			io.WriteString(w, rss)
		case "/plain/", "/none":
			io.WriteString(w, "<html></html>")
		default:
			n := active.Add(1)
			for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
			}
			time.Sleep(20 * time.Millisecond)
			active.Add(-1)
			if r.URL.Path == "/feed" || r.URL.Path == "/index.xml" {
				io.WriteString(w, rss)
				return
			}
			w.WriteHeader(404)
		}
	})
	f := newFetcher()
	check := func(path string, want ...Candidate) {
		got, err := f.Discover(context.Background(), s.URL+path)
		if err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: %v %v", path, got, err)
		}
	}
	check("/page", Candidate{s.URL + "/b/atom", "A"}, Candidate{s.URL + "/r", "Page"})
	check("/direct", Candidate{s.URL + "/direct", "T & Co"})
	check("/plain/", Candidate{s.URL + "/feed", "T & Co"}, Candidate{s.URL + "/index.xml", "T & Co"})
	if peak.Load() > 3 {
		t.Error("too many probes at once:", peak.Load())
	}
	empty := static(t, "text/html", []byte("<html></html>"))
	if _, err := f.Discover(context.Background(), empty.URL); err != nil && !errors.Is(err, ErrNotFeed) {
		t.Error(err)
	}
	gone := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			w.WriteHeader(404)
		}
	})
	if _, err := f.Discover(context.Background(), gone.URL); !errors.Is(err, ErrNotFeed) {
		t.Error(err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(rss), "text/xml")
	f.Add([]byte(`<feed xmlns="http://www.w3.org/2005/Atom"><entry><content type="html">&lt;a href=x&gt;&lt;svg&gt;&lt;img src=y onerror=z&gt;</content></entry></feed>`), "")
	f.Add([]byte(`{"version":"https://jsonfeed.org/version/1","items":[{"content_html":"<math><style><img src=x>"}]}`), "application/json; charset=koi8-r")
	base, _ := url.Parse("https://example.com/feed")
	f.Fuzz(func(t *testing.T, data []byte, ct string) {
		p, err := parse(data, ct, base)
		if err != nil {
			return
		}
		for _, it := range p.Items {
			assertSafe(t, it.HTML)
		}
	})
}

func FuzzSanitise(f *testing.F) {
	f.Add(`<a href="javascript:1"><img src=x onerror=1><svg><style></style></svg>`)
	f.Add(`<noscript><p title="</noscript><img src=x onerror=1>">`)
	base, _ := url.Parse("https://example.com/")
	f.Fuzz(func(t *testing.T, s string) {
		out, _ := sanitise(s, base)
		assertSafe(t, out)
		plain(s)
	})
}

// Very long articles skip the tree, which takes a lot of memory. They must come
// out as safe as others, and what we stored before must stay as it is.
func TestVeryLongArticles(t *testing.T) {
	t.Parallel()
	base, _ := url.Parse("https://example.com/")
	const bad = `<p onclick="x()">Hi<script>alert(1)</script><a href="javascript:x">l</a><img src=x onerror=1><noscript><p title="</noscript><img src=x onerror=1>"></p><svg><style></style></svg>`
	out, _ := sanitise(strings.Repeat(bad, maxTree/len(bad)+1), base)
	assertSafe(t, out)
	if !strings.Contains(out, "Hi") {
		t.Errorf("the text is gone: %.200s", out)
	}
	const good = `<p>Some “text” &amp; a <a href="/x">link</a></p><img src="https://example.com/i.png" width="5"><video src="v.mp4"></video>`
	part, _ := sanitise(good, base)
	long := strings.Repeat(part, maxTree/len(part)+1)
	if again, _ := sanitise(long, base); again != long {
		t.Errorf("changed: %.300s\n%.300s", part, again)
	}
}

func TestItemClean(t *testing.T) {
	t.Parallel()
	it := Item{GUID: " 1 ", URL: "javascript:x", Title: " a\n b ", Author: strings.Repeat("x", 2000), ImageURL: "//example.com/x", HTML: `<a href="/rel">x</a> <b>y</b>`}
	if !it.Clean() || it.GUID != "1" || it.URL != "" || it.Title != "a b" || len(it.Author) != maxTitleRunes || it.ImageURL != "" || it.Text != "x y" || strings.Contains(it.HTML, "/rel") {
		t.Errorf("%+v", it)
	}
	it = Item{GUID: "1", URL: "https://example.com/a/b", HTML: `<p>A <a href="c">c</a></p>`}
	if !it.Clean() || it.Title != "A c" || !strings.Contains(it.HTML, `href="https://example.com/a/c"`) {
		t.Errorf("%+v", it)
	}
	before := it
	if it.Clean(); it != before {
		t.Errorf("not stable: %+v", it)
	}
	it = Item{URL: "https://example.com/a", HTML: `<img src="/first.png"><img src="/second.png">`}
	if !it.Clean() || it.GUID != "https://example.com/a" || it.ImageURL != "https://example.com/first.png" {
		t.Errorf("%+v", it)
	}
	if (&Item{HTML: " <p></p>"}).Clean() {
		t.Error("an article with nothing in it")
	}
}

func TestLargeFeedsAreParsedOneAtATime(t *testing.T) {
	t.Parallel()
	const head, tail = `<rss version="2.0"><channel><title>T</title><item><title>x</title><description>`, `</description></item></channel></rss>`
	big := static(t, "text/xml", []byte(head+strings.Repeat("word ", bigFeedBytes/5)+tail))
	small := static(t, "text/xml", []byte(head+"word"+tail))
	f := newFetcher()
	f.bigFeed <- struct{}{} // as if another one were being parsed
	if _, err := f.Fetch(context.Background(), Request{URL: small.URL}); err != nil {
		t.Errorf("a small feed had to wait: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := f.Fetch(ctx, Request{URL: big.URL}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a large feed did not wait: %v", err)
	}
	<-f.bigFeed
	for range 2 { // and it gives the slot back
		if _, err := f.Fetch(context.Background(), Request{URL: big.URL}); err != nil {
			t.Error(err)
		}
	}
}

func TestLongAddresses(t *testing.T) {
	t.Parallel()
	const start = "https://a.example/"
	if _, err := CleanURL(start + strings.Repeat("x", maxURL-len(start))); err != nil {
		t.Error(err)
	}
	if _, err := CleanURL(start + strings.Repeat("x", maxURL-len(start)+1)); !errors.Is(err, ErrBadURL) {
		t.Error("too long:", err)
	}
	// A feed that moves to a very long address is read, but keeps its old one.
	feed := static(t, "text/xml", []byte(`<rss version="2.0"><channel><title>T</title><item><title>x</title></item></channel></rss>`))
	for length, kept := range map[int]bool{100: false, 3000: true} {
		moved := httptest.NewServer(http.RedirectHandler(feed.URL+"/"+strings.Repeat("x", length), http.StatusMovedPermanently))
		res, err := newFetcher().Fetch(context.Background(), Request{URL: moved.URL})
		moved.Close()
		if err != nil || (res.MovedTo == "") != kept {
			t.Errorf("moved to %d characters: %.60q %v", length, res.MovedTo, err)
		}
	}
}
