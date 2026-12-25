package api

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/events"
	"github.com/Kavinraja-G/DailyRill/internal/store"
)

func TestUserData(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	e := newEnv(t, func(d *Deps) { d.Config.DataDir = dir })
	a, alice := e.user("alice", true)
	b, bob := e.user("bob", false)
	f, err := e.d.Store.CreateFeed(ctx, a.ID, "https://a.example/", "SECRET", nil)
	e.check(err)
	e.save(f.ID, item("1", time.Now()), item("2", time.Now()))
	g, err := e.d.Store.CreateFeed(ctx, b.ID, "https://b.example/", "", nil)
	e.check(err)
	e.save(g.ID, item("3", time.Now()))

	// Far less time than the transfer takes, as with a large file and the real limits.
	srv := httptest.NewUnstartedServer(e.h)
	srv.Config.ReadTimeout, srv.Config.WriteTimeout = 300*time.Millisecond, 300*time.Millisecond
	srv.Start()
	defer srv.Close()
	do := func(token, method string, body io.Reader) *http.Response {
		t.Helper()
		r, err := http.NewRequest(method, srv.URL+"/api/v1/me/data", body)
		e.check(err)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		res, err := http.DefaultClient.Do(r)
		e.check(err)
		return res
	}
	get := func(token string) []byte {
		t.Helper()
		res := do(token, "GET", nil)
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/zip" ||
			!strings.HasPrefix(res.Header.Get("Content-Disposition"), `attachment; filename="dailyrill-export-20`) {
			t.Fatalf("%d %v %v", res.StatusCode, res.Header, err)
		}
		return data
	}
	text := func(data []byte) (all string) {
		t.Helper()
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		e.check(err)
		for _, f := range z.File {
			r, err := f.Open()
			e.check(err)
			b, err := io.ReadAll(r)
			e.check(err)
			all += string(b)
		}
		return all
	}
	type line struct {
		Percent *int
		Done    *store.Imported
		Error   *struct{ Code, Message string }
	}
	send := func(token string, body io.Reader) (lines []line) {
		t.Helper()
		res := do(token, "POST", body)
		defer res.Body.Close()
		if res.StatusCode != 200 {
			b, _ := io.ReadAll(res.Body)
			t.Fatalf("%d %s", res.StatusCode, b)
		}
		for s := bufio.NewScanner(res.Body); s.Scan(); {
			var l line
			e.check(json.Unmarshal(s.Bytes(), &l))
			lines = append(lines, l)
		}
		return lines
	}

	file := get(alice)
	if all := text(file); !strings.Contains(all, "SECRET") || !strings.Contains(all, `"program": "test"`) {
		t.Error("alice's file:", all)
	}
	if all := text(get(bob)); strings.Contains(all, "SECRET") || !strings.Contains(all, "b.example") {
		t.Error("bob's file:", all)
	}

	news, cancel := e.d.Bus.Subscribe(b.ID)
	defer cancel()
	r, w := io.Pipe()
	go func() { // a slow connection
		for part := range slices.Chunk(file, len(file)/6) {
			time.Sleep(150 * time.Millisecond)
			w.Write(part)
			if left, _ := os.ReadDir(dir); len(left) > 1 {
				t.Error("too many files:", left)
			}
		}
		w.Close()
	}()
	lines := send(bob, r)
	last := lines[len(lines)-1]
	if len(lines) < 2 || lines[0].Percent == nil || last.Done == nil || last.Done.Feeds != 1 || last.Done.Articles != 2 || last.Done.Notes == nil {
		t.Errorf("%+v", lines)
	}
	select {
	case ev := <-news:
		if ev.Name != events.FeedUpdated {
			t.Error(ev)
		}
	default:
		t.Error("open browsers do not hear of it")
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Error("left behind:", left)
	}
	if body := e.call(bob, "GET", "/articles", "", 200); strings.Count(body, `"feed_id"`) != 3 {
		t.Error(body)
	}
	if body := e.call(alice, "GET", "/feeds", "", 200); strings.Contains(body, "b.example") {
		t.Error("alice got something of bob's:", body)
	}

	// Damage that shows only when all of it is read comes as the last line.
	damaged := bytes.Clone(file)
	damaged[bytes.Index(damaged, []byte("articles.jsonl"))+30] ^= 0xFF
	lines = send(bob, bytes.NewReader(damaged))
	if last := lines[len(lines)-1]; last.Error == nil || last.Error.Code != "bad_file" || !strings.Contains(last.Error.Message, "damaged") {
		t.Errorf("%+v", last)
	}
}
