package feed

import (
	"bytes"
	"mime"
	"regexp"
	"unicode/utf8"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/unicode"
)

var xmlEncoding = regexp.MustCompile(`^(<\?xml\s[^>]*?)\s+encoding\s*=\s*(?:"([^"]*)"|'([^']*)')`)

// toUTF8 decodes a feed, drops the BOM, leading whitespace and control
// characters, and removes the XML encoding declaration so that the parser does
// not decode a second time.
func toUTF8(data []byte, contentType string) []byte {
	var enc encoding.Encoding
	switch {
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		data = data[3:]
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}), len(data) > 1 && data[0] == 0 && data[1] == '<':
		enc = unicode.UTF16(unicode.BigEndian, unicode.UseBOM)
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}), len(data) > 1 && data[0] == '<' && data[1] == 0:
		enc = unicode.UTF16(unicode.LittleEndian, unicode.UseBOM)
	// Non-ASCII text that is valid UTF-8 is UTF-8, whatever the labels claim.
	case utf8.Valid(data) && bytes.ContainsFunc(data, func(r rune) bool { return r >= utf8.RuneSelf }):
	default:
		label := ""
		if m := xmlEncoding.FindSubmatch(bytes.TrimLeft(data, " \t\r\n")); m != nil {
			label = string(m[2]) + string(m[3])
		}
		if e, _ := charset.Lookup(label); e == nil {
			_, params, _ := mime.ParseMediaType(contentType)
			label = params["charset"]
		}
		e, name := charset.Lookup(label)
		switch {
		case e != nil && name != "utf-8" && name != "utf-16le" && name != "utf-16be" && name != "replacement":
			enc = e
		case e == nil && !utf8.Valid(data):
			enc, _ = charset.Lookup("windows-1252")
		}
	}
	if enc != nil {
		if out, err := enc.NewDecoder().Bytes(data); err == nil {
			data = out
		}
	}
	clean := make([]byte, 0, len(data))
	for _, b := range data {
		if b >= 0x20 || b == '\t' || b == '\n' || b == '\r' {
			clean = append(clean, b)
		}
	}
	clean = bytes.TrimLeft(bytes.TrimPrefix(clean, []byte("\uFEFF")), " \t\r\n")
	return xmlEncoding.ReplaceAll(clean, []byte("$1"))
}
