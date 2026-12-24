// Package opml reads and writes OPML subscription lists.
package opml

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/unicode"
)

const (
	maxDepth = 32
	maxBytes = 10 << 20
)

// Outline is a feed, or a folder when FeedURL is empty.
type Outline struct {
	Title, FeedURL, SiteURL string
	Children                []Outline
}

var (
	errNotOPML  = errors.New("this is not a readable OPML file")
	errTooLarge = errors.New("the OPML file is too large")
)

// Parse reads an OPML file. Folders nested more than 32 deep are flattened
// into the folder at that depth.
func Parse(r io.Reader) ([]Outline, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, errTooLarge
	}
	utf16 := bytes.HasPrefix(data, []byte{0xFF, 0xFE}) || bytes.HasPrefix(data, []byte{0xFE, 0xFF})
	if utf16 {
		data, err = unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewDecoder().Bytes(data)
		if err != nil {
			return nil, errNotOPML
		}
	}
	// The XML decoder rejects control characters outright.
	clean := data[:0]
	for _, b := range data {
		if b >= 0x20 || b == '\t' || b == '\n' || b == '\r' {
			clean = append(clean, b)
		}
	}
	clean = bytes.TrimLeft(bytes.TrimPrefix(clean, []byte("\uFEFF")), " \t\r\n")

	d := xml.NewDecoder(bytes.NewReader(clean))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = func(label string, in io.Reader) (io.Reader, error) {
		if utf16 { // already converted
			return in, nil
		}
		return charset.NewReaderLabel(label, in)
	}

	// stack[0] collects the top level; each open folder adds a level.
	stack := []*Outline{{}}
	var pushed []bool // per open <outline>: whether it added a level
	isOPML := false
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errNotOPML
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if strings.EqualFold(t.Name.Local, "opml") {
				isOPML = true
			}
			if !strings.EqualFold(t.Name.Local, "outline") {
				continue
			}
			o := outlineFrom(t)
			// A feed's children go beside it; so do those of folders that are too deep.
			push := o.FeedURL == "" && len(stack) <= maxDepth
			pushed = append(pushed, push)
			if push {
				stack = append(stack, &o)
			} else if o.FeedURL != "" {
				top := stack[len(stack)-1]
				top.Children = append(top.Children, o)
			}
		case xml.EndElement:
			if !strings.EqualFold(t.Name.Local, "outline") || len(pushed) == 0 {
				continue
			}
			push := pushed[len(pushed)-1]
			pushed = pushed[:len(pushed)-1]
			if !push {
				continue
			}
			o := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if o.Title != "" || len(o.Children) > 0 {
				top := stack[len(stack)-1]
				top.Children = append(top.Children, *o)
			}
		}
	}
	if !isOPML || len(pushed) != 0 {
		return nil, errNotOPML
	}
	return stack[0].Children, nil
}

func outlineFrom(t xml.StartElement) (o Outline) {
	var text string
	for _, a := range t.Attr {
		v := strings.TrimSpace(a.Value)
		switch strings.ToLower(a.Name.Local) {
		case "title":
			o.Title = v
		case "text":
			text = v
		case "xmlurl":
			o.FeedURL = v
		case "htmlurl":
			o.SiteURL = v
		}
	}
	if o.Title == "" {
		o.Title = text
	}
	return o
}

type xmlOutline struct {
	Text     string       `xml:"text,attr"`
	Title    string       `xml:"title,attr,omitempty"`
	Type     string       `xml:"type,attr,omitempty"`
	XMLURL   string       `xml:"xmlUrl,attr,omitempty"`
	HTMLURL  string       `xml:"htmlUrl,attr,omitempty"`
	Children []xmlOutline `xml:"outline"`
}

type xmlDocument struct {
	XMLName  xml.Name     `xml:"opml"`
	Version  string       `xml:"version,attr"`
	Title    string       `xml:"head>title"`
	Outlines []xmlOutline `xml:"body>outline"`
}

// Write produces an OPML 2.0 document.
func Write(w io.Writer, title string, outlines []Outline) error {
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	e := xml.NewEncoder(w)
	e.Indent("", "  ")
	if err := e.Encode(xmlDocument{Version: "2.0", Title: title, Outlines: convert(outlines)}); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}

func convert(in []Outline) []xmlOutline {
	var out []xmlOutline
	for _, o := range in {
		x := xmlOutline{Text: o.Title, Title: o.Title, XMLURL: o.FeedURL, HTMLURL: o.SiteURL, Children: convert(o.Children)}
		if o.FeedURL != "" {
			x.Type = "rss"
		}
		out = append(out, x)
	}
	return out
}
