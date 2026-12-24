// Package xmlclean repairs what most often makes real XML files unreadable.
package xmlclean

import "bytes"

// Clean drops control characters, which XML forbids, and a byte order mark or
// blank lines before the first tag. The text must be UTF-8 or another encoding
// that extends ASCII.
func Clean(data []byte) []byte {
	clean := make([]byte, 0, len(data))
	for _, b := range data {
		if b >= 0x20 || b == '\t' || b == '\n' || b == '\r' {
			clean = append(clean, b)
		}
	}
	return bytes.TrimLeft(bytes.TrimPrefix(clean, []byte("\uFEFF")), " \t\r\n")
}
