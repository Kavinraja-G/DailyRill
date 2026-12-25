package userdata

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"strings"
	"testing"
	"time"
)

func seq[T any](list ...T) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		for _, v := range list {
			if !yield(v, nil) {
				return
			}
		}
	}
}

func open(data []byte) (*File, error) { return Open(bytes.NewReader(data), int64(len(data))) }

func collect[T any](seq iter.Seq2[T, error]) (out []T, err error) {
	for v, err := range seq {
		if err != nil {
			return out, err
		}
		out = append(out, v)
	}
	return out, nil
}

// pack makes a zip from names and contents in turn.
func pack(t *testing.T, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		f, err := z.Create(files[i])
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(files[i+1]))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const head = `{"format":"dailyrill","version":1}`

func TestRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	info := Info{CreatedAt: at, Program: "test", Folders: [][]string{{"News"}, {"News", "a/b \"c\""}}}
	feeds := []Feed{{URL: "https://a.example/?a=1&b=2", Title: "A <b>", Folder: []string{"News"}}, {URL: "https://b.example/"}}
	articles := []Article{
		{Feed: "https://b.example/", GUID: "1", Title: "Ünï \u2028 & <x>", HTML: "<p>a\nb</p>", PublishedAt: at, Read: true, ReadAt: at, Starred: true},
		{Feed: "https://b.example/", GUID: "2", HTML: strings.Repeat("long ", 300_000)},
		{Feed: "https://b.example/", GUID: "3", Removed: true},
	}
	var b bytes.Buffer
	if err := Write(&b, info, feeds, seq(articles...)); err != nil {
		t.Fatal(err)
	}
	f, err := open(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Check(); err != nil {
		t.Fatal(err)
	}
	if info.Format, info.Version = "dailyrill", 1; !reflect.DeepEqual(f.Info, info) {
		t.Errorf("info %+v", f.Info)
	}
	if got, err := collect(f.Feeds()); err != nil || !reflect.DeepEqual(got, feeds) {
		t.Errorf("feeds %+v %v", got, err)
	}
	var percent []int
	if got, err := collect(f.Articles(func(p int) { percent = append(percent, p) })); err != nil || !reflect.DeepEqual(got, articles) {
		t.Errorf("articles %.300v %v", got, err)
	}
	if len(percent) == 0 || percent[len(percent)-1] != 100 {
		t.Errorf("progress %v", percent)
	}
	stop := errors.New("stop")
	if err := Write(&b, info, feeds, func(yield func(Article, error) bool) { yield(Article{}, stop) }); err != stop {
		t.Errorf("an error on the way gave %v", err)
	}
}

func TestOtherFiles(t *testing.T) {
	good := pack(t, infoName, head, feedsName, `{"url":"https://a.example/"}`, articlesName, strings.Repeat(`{"feed":"https://a.example/","guid":"1"}`+"\n", 1000))
	damaged := bytes.Clone(good)
	i := bytes.Index(damaged, []byte(articlesName)) + len(articlesName) + 5
	damaged[i] ^= 0xFF
	manyEntries := make([]string, 0, 200_000)
	for i := range 100_000 {
		manyEntries = append(manyEntries, fmt.Sprintf("a file with quite a long name %d", i), "")
	}
	for name, c := range map[string]struct {
		data []byte
		err  error
	}{
		"empty":             {nil, ErrNotData},
		"text":              {[]byte("hello"), ErrNotData},
		"cut short":         {good[:len(good)-30], ErrNotData},
		"another zip":       {pack(t, "a.txt", "hello"), ErrNotData},
		"no articles":       {pack(t, infoName, head, feedsName, ""), ErrNotData},
		"another format":    {pack(t, infoName, `{"format":"x","version":1}`, feedsName, "", articlesName, ""), ErrNotData},
		"not JSON":          {pack(t, infoName, `hello`, feedsName, "", articlesName, ""), ErrNotData},
		"huge description":  {pack(t, infoName, `{"format":"dailyrill","version":1,"folders":[`+strings.Repeat(`[],`, maxInfo/3)+`[]]}`, feedsName, "", articlesName, ""), ErrNotData},
		"newer":             {pack(t, infoName, `{"format":"dailyrill","version":2,"folders":"changed"}`, feedsName, "", articlesName, ""), ErrNewer},
		"changed":           {pack(t, infoName, `{"format":"dailyrill","version":1,"folders":7}`, feedsName, "", articlesName, ""), ErrDamaged},
		"flipped bits":      {damaged, ErrDamaged},
		"millions of files": {pack(t, manyEntries...), ErrNotData},
		"bomb":              {pack(t, infoName, head, feedsName, "", articlesName, strings.Repeat("\n", freeBytes+20<<20)), ErrDamaged},
	} {
		f, err := open(c.data)
		if err == nil {
			err = f.Check()
		}
		if !errors.Is(err, c.err) {
			t.Errorf("%s: %v, want %v", name, err, c.err)
		}
	}
	if f, err := open(good); err != nil || f.Check() != nil {
		t.Error("the good file was refused")
	}
	// Some browsers unpack downloads, and people pack them again.
	f, err := open(pack(t, "__MACOSX/._"+infoName, "x", "my data/"+articlesName, "", "my data/"+infoName, head, "my data/"+feedsName, ""))
	if err != nil || f.Check() != nil {
		t.Error("packed again:", err)
	}
}

func TestLines(t *testing.T) {
	read := func(articles string) ([]Article, error) {
		f, err := open(pack(t, infoName, head, feedsName, "", articlesName, articles))
		if err != nil {
			t.Fatal(err)
		}
		return collect(f.Articles(func(int) {}))
	}
	// Empty lines, unknown fields, Windows line ends, no line end at the end.
	got, err := read("\n" + `{"guid":"1","future":{"a":[1]}}` + "\r\n\n" + `{"guid":"2"}`)
	if err != nil || len(got) != 2 || got[0].GUID != "1" || got[1].GUID != "2" {
		t.Errorf("%+v %v", got, err)
	}
	// One that fills the buffer exactly, at the end of the file.
	exact := `{"guid":"` + strings.Repeat("x", 64<<10-11) + `"}`
	if got, err := read(exact); err != nil || len(got) != 1 || len(exact) != 64<<10 {
		t.Errorf("%d articles of %d bytes, %v", len(got), len(exact), err)
	}
	// One that is far too long does not spoil the rest.
	got, err = read(`{"guid":"1"}` + "\n" + `{"guid":"big","html":"` + strings.Repeat("x", maxLine) + `"}` + "\n" + `{"guid":"3"}` + "\n")
	if err != nil || len(got) != 3 || got[1].GUID != "" || got[2].GUID != "3" {
		t.Errorf("%d articles, %v", len(got), err)
	}
	got, err = read(`{"guid":"1"}` + "\n" + `{"guid":` + "\n" + `{"guid":"3"}`)
	if !errors.Is(err, ErrDamaged) || !strings.Contains(err.Error(), "line 2 of articles.jsonl") || len(got) != 1 {
		t.Errorf("%+v %v", got, err)
	}
	f, err := open(pack(t, infoName, head, feedsName, strings.Repeat(`{"url":"a"}`+"\n", maxFeeds+1), articlesName, ""))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := collect(f.Feeds()); !errors.Is(err, ErrTooMany) || len(got) != maxFeeds {
		t.Errorf("%d feeds, %v", len(got), err)
	}
}

func FuzzOpen(f *testing.F) {
	var b bytes.Buffer
	Write(&b, Info{}, []Feed{{URL: "u"}}, seq(Article{GUID: "1", HTML: "<p>x</p>"}))
	f.Add(b.Bytes())
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := open(data)
		if err != nil {
			return
		}
		file.Check()
		collect(file.Feeds())
		collect(file.Articles(func(int) {}))
	})
}
