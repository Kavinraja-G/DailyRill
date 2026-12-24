package opml

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

func parse(t *testing.T, s string) []Outline {
	t.Helper()
	out, err := Parse(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRoundTrip(t *testing.T) {
	in := []Outline{
		{Title: `News & "<stuff>"`, Children: []Outline{
			{Title: "Ünï", FeedURL: "https://a.example/f?x=1&y=2", SiteURL: "https://a.example/"},
			{Title: "Empty"},
		}},
		{Title: "B", FeedURL: "https://b.example/f"},
	}
	var buf bytes.Buffer
	if err := Write(&buf, "Subs & more", in); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `<opml version="2.0">`) {
		t.Fatal(buf.String())
	}
	if got := parse(t, buf.String()); !reflect.DeepEqual(got, in) {
		t.Fatalf("%+v", got)
	}
}

func TestTolerant(t *testing.T) {
	got := parse(t, "\uFEFF\n<OPML><body><outline text='Caf&eacute;&nbsp;x' XMLURL='https://a/?a=1&b=2' htmlurl='https://a'>"+
		"<outline text='child' xmlUrl='https://c'/></outline><outline title='' text='Dir'></outline><outline/></body></OPML>")
	want := []Outline{
		{Title: "Café\u00a0x", FeedURL: "https://a/?a=1&b=2", SiteURL: "https://a"},
		{Title: "child", FeedURL: "https://c"},
		{Title: "Dir"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}

func TestEncodings(t *testing.T) {
	doc := `<?xml version="1.0" encoding="windows-1251"?><opml><body><outline text="Привет" xmlUrl="u"/></body></opml>`
	cp, _ := charmap.Windows1251.NewEncoder().String(doc)
	wide, _ := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().String(strings.Replace(doc, "windows-1251", "utf-16", 1))
	for _, s := range []string{cp, wide} {
		if got := parse(t, s); got[0].Title != "Привет" {
			t.Fatalf("%+v", got)
		}
	}
}

func TestDepth(t *testing.T) {
	got := parse(t, "<opml><body>"+strings.Repeat("<outline text='d'>", 100)+"<outline text='f' xmlUrl='u'/>"+
		strings.Repeat("</outline>", 100)+"</body></opml>")
	depth, feeds := 0, 0
	var walk func([]Outline, int)
	walk = func(o []Outline, d int) {
		for _, x := range o {
			depth = max(depth, d)
			if x.FeedURL != "" {
				feeds++
			}
			walk(x.Children, d+1)
		}
	}
	walk(got, 1)
	if depth > maxDepth+1 || feeds != 1 {
		t.Fatal(depth, feeds)
	}
}

func TestInvalid(t *testing.T) {
	for _, s := range []string{"", "hello", "<html></html>", "<opml><body><outline text='a'>"} {
		if _, err := Parse(strings.NewReader(s)); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func FuzzOPML(f *testing.F) {
	f.Add([]byte(`<opml><body><outline text="a"><outline xmlUrl="b" title="&amp;&#10;"/></outline></body></opml>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		first, err := Parse(bytes.NewReader(data))
		if err != nil {
			return
		}
		var buf bytes.Buffer
		if err := Write(&buf, "t", first); err != nil {
			t.Fatal(err)
		}
		second, err := Parse(&buf)
		if err != nil || !reflect.DeepEqual(first, second) {
			t.Fatalf("%v\n%#v\n%#v", err, first, second)
		}
	})
}
