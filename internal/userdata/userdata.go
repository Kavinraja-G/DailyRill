// Package userdata reads and writes the file with everything one person has in
// DailyRill. docs/export-format.md describes it.
package userdata

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"path"
	"strings"
	"time"
)

const (
	format  = "dailyrill"
	version = 1

	infoName     = "dailyrill.json"
	feedsName    = "feeds.jsonl"
	articlesName = "articles.jsonl"
)

// Limits for files that may come from anyone.
const (
	maxDirectory = 4 << 20 // of the zip itself, which is read into memory
	maxInfo      = 1 << 20
	maxLine      = 4 << 20 // one article; a long novel has about 1 MB
	maxRatio     = 100     // packed text is rarely more than 20 times smaller
	freeBytes    = 100 << 20
)

// Info describes the file. The feeds and articles follow it line by line.
type Info struct {
	Format    string                     `json:"format"`
	Version   int                        `json:"version"`
	CreatedAt time.Time                  `json:"created_at"`
	Program   string                     `json:"program"`
	Settings  map[string]json.RawMessage `json:"settings"`
	Folders   [][]string                 `json:"folders"` // the names from the top down
}

type Feed struct {
	URL         string   `json:"url"`
	SiteURL     string   `json:"site_url,omitempty"`
	Title       string   `json:"title,omitempty"`        // the feed's own
	CustomTitle string   `json:"custom_title,omitempty"` // the user's
	Folder      []string `json:"folder,omitempty"`
}

type Article struct {
	Feed string `json:"feed"` // its URL
	GUID string `json:"guid"`
	// Removed articles were read and cleaned up. Only Feed and GUID are set.
	Removed     bool      `json:"removed,omitempty"`
	URL         string    `json:"url,omitempty"`
	Title       string    `json:"title,omitempty"`
	Author      string    `json:"author,omitempty"`
	ImageURL    string    `json:"image_url,omitempty"`
	PublishedAt time.Time `json:"published_at,omitzero"`
	Read        bool      `json:"read,omitempty"`
	ReadAt      time.Time `json:"read_at,omitzero"`
	Starred     bool      `json:"starred,omitempty"`
	HTML        string    `json:"html,omitempty"`
}

// Size is how much text there is, which is what takes memory.
func (f Feed) Size() int {
	n := len(f.URL) + len(f.SiteURL) + len(f.Title) + len(f.CustomTitle)
	for _, name := range f.Folder {
		n += len(name)
	}
	return n
}

func (a Article) Size() int {
	return len(a.Feed) + len(a.GUID) + len(a.URL) + len(a.Title) + len(a.Author) + len(a.ImageURL) + len(a.HTML)
}

// FileError says in plain English what is wrong with a file.
type FileError string

func (e FileError) Error() string { return string(e) }

const (
	ErrNotData = FileError("this file is not an export from DailyRill or FreshRSS")
	ErrNewer   = FileError("this file was made by a newer version of DailyRill. Update this server first")
	ErrDamaged = FileError("the file is damaged or incomplete")
	ErrTooMany = FileError("the file has too many feeds")
	ErrPartial = FileError("this export has only some of the articles. In FreshRSS, choose “Download user database as SQLite” on the same page")
)

// Write streams the file, so that its size does not matter.
func Write(w io.Writer, info Info, feeds []Feed, articles iter.Seq2[Article, error]) error {
	z := zip.NewWriter(w)
	info.Format, info.Version = format, version
	entry := func(name string) (*json.Encoder, error) {
		f, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: info.CreatedAt})
		if err != nil {
			return nil, err
		}
		enc := json.NewEncoder(f)
		enc.SetEscapeHTML(false) // easier to read, and smaller
		return enc, nil
	}
	enc, err := entry(infoName)
	if err != nil {
		return err
	}
	enc.SetIndent("", "  ")
	if err := enc.Encode(info); err != nil {
		return err
	}
	if enc, err = entry(feedsName); err != nil {
		return err
	}
	for _, f := range feeds {
		if err := enc.Encode(f); err != nil {
			return err
		}
	}
	if enc, err = entry(articlesName); err != nil {
		return err
	}
	for a, err := range articles {
		if err != nil {
			return err
		}
		if err := enc.Encode(a); err != nil {
			return err
		}
	}
	return z.Close()
}

// File is an export that someone wants to import.
type File struct {
	Info
	size            int64
	feeds, articles *zip.File
}

// Open reads what the file is and leaves the rest for later.
func Open(r io.ReaderAt, size int64) (*File, error) {
	guard := &limitedReaderAt{r, maxDirectory}
	z, err := zip.NewReader(guard, size)
	if err != nil {
		return nil, ErrNotData
	}
	guard.left = 1<<63 - 1
	f := &File{size: size}
	var info *zip.File
	partial := false
	for _, entry := range z.File {
		for _, start := range []string{"feeds_", "feed_", "starred_"} { // from FreshRSS
			partial = partial || strings.HasPrefix(entry.Name, start)
		}
		switch path.Base(entry.Name) { // it may be in a folder if someone packed it again
		case infoName:
			info = entry
		case feedsName:
			f.feeds = entry
		case articlesName:
			f.articles = entry
		}
	}
	if info == nil || f.feeds == nil || f.articles == nil {
		if partial {
			return nil, ErrPartial
		}
		return nil, ErrNotData
	}
	in, err := info.Open()
	if err != nil {
		return nil, ErrNotData
	}
	defer in.Close()
	data, err := io.ReadAll(io.LimitReader(in, maxInfo+1))
	if err != nil {
		return nil, ErrDamaged
	}
	// Looked at first, because a newer version may have changed the rest.
	var kind struct {
		Format  string
		Version int
	}
	if len(data) > maxInfo || json.Unmarshal(data, &kind) != nil || kind.Format != format || kind.Version < 1 {
		return nil, ErrNotData
	}
	if kind.Version > version {
		return nil, ErrNewer
	}
	if json.Unmarshal(data, &f.Info) != nil {
		return nil, ErrDamaged
	}
	return f, nil
}

// Check reads the whole file once, so that a damaged one is noticed before
// anything of it is used.
func (f *File) Check() error {
	left := f.size*maxRatio + freeBytes
	for _, entry := range []*zip.File{f.feeds, f.articles} {
		in, err := entry.Open()
		if err != nil {
			return ErrDamaged
		}
		n, err := io.Copy(io.Discard, io.LimitReader(in, left+1)) // compares the checksum at the end
		in.Close()
		if left -= n; err != nil || left < 0 {
			return ErrDamaged
		}
	}
	return nil
}

// Feeds reads one feed after the other.
func (f *File) Feeds() iter.Seq2[Feed, error] { return lines[Feed](f.feeds, func(int) {}) }

func (f *File) Details() Info { return f.Info }

func (f *File) Notes() []string { return nil }

func (f *File) Close() error { return nil }

// Articles reads one article after the other. progress hears the percentage
// that has been read, whenever it changes.
func (f *File) Articles(progress func(percent int)) iter.Seq2[Article, error] {
	return lines[Article](f.articles, progress)
}

// lines yields the JSON value of each line. One that is far too long comes out
// empty, so that it does not spoil the rest of the file.
func lines[T any](entry *zip.File, progress func(percent int)) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var none T
		in, err := entry.Open()
		if err != nil {
			yield(none, ErrDamaged)
			return
		}
		defer in.Close()
		r := bufio.NewReaderSize(in, 64<<10)
		var line []byte
		var read, percent uint64
		for n := 1; ; n++ {
			line = line[:0]
			size := 0
			for more := true; more; {
				var part []byte
				part, more, err = r.ReadLine()
				if size += len(part); size <= maxLine {
					line = append(line, part...)
				}
				if err != nil {
					break
				}
			}
			if err == io.EOF && size == 0 {
				return
			} else if err != nil && err != io.EOF {
				yield(none, ErrDamaged)
				return
			}
			var v T
			if size > 0 && size <= maxLine {
				if err := json.Unmarshal(line, &v); err != nil {
					yield(none, fmt.Errorf("%w: line %d of %s cannot be read", ErrDamaged, n, path.Base(entry.Name)))
					return
				}
			}
			if size > 0 && !yield(v, nil) {
				return
			}
			read += uint64(size) + 1
			if p := min(read*100/max(entry.UncompressedSize64, 1), 100); p != percent {
				percent = p
				progress(int(p))
			}
		}
	}
}

// limitedReaderAt fails after a number of bytes. A hostile zip can list millions
// of files, and all of that list is read into memory.
type limitedReaderAt struct {
	r    io.ReaderAt
	left int64
}

func (l *limitedReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if l.left -= int64(len(p)); l.left < 0 {
		return 0, ErrNotData
	}
	return l.r.ReadAt(p, off)
}
