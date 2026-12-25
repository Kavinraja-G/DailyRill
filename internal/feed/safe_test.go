package feed

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func assertSafe(t *testing.T, s string) {
	z := html.NewTokenizer(strings.NewReader(s))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		tok := z.Token()
		switch tok.Data {
		case "script", "style", "iframe", "form", "input", "object", "embed", "svg", "math", "base", "meta", "link":
			t.Fatalf("element %s in %q", tok.Data, s)
		}
		for _, a := range tok.Attr {
			v := strings.ToLower(strings.TrimSpace(a.Val))
			switch {
			case strings.HasPrefix(a.Key, "on"), a.Key == "style", a.Key == "class", a.Key == "id":
				t.Fatalf("attribute %s in %q", a.Key, s)
			case a.Key == "href" && !strings.HasPrefix(v, "http") && !strings.HasPrefix(v, "mailto:"),
				(a.Key == "src" || a.Key == "poster") && !strings.HasPrefix(v, "http"):
				t.Fatalf("url %q in %q", a.Val, s)
			}
		}
	}
}
