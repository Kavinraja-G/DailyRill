package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/auth"
	"github.com/Kavinraja-G/DailyRill/internal/pgtest"
)

// The test binary doubles as the server, so that tests can start and kill real processes.
func TestMain(m *testing.M) {
	if os.Getenv("DAILYRILL_TEST_SERVE") != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

type replica struct {
	t      *testing.T
	base   string
	cmd    *exec.Cmd
	logs   *lockedBuffer
	cookie string
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func startReplica(t *testing.T, address string) *replica {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := l.Addr().String()
	l.Close()
	r := &replica{t: t, base: "http://" + listen, cmd: exec.Command(os.Args[0]), logs: &lockedBuffer{}}
	r.cmd.Env = append(os.Environ(), "DAILYRILL_TEST_SERVE=1", "DAILYRILL_LISTEN="+listen, "DAILYRILL_DATABASE_URL="+address,
		"DAILYRILL_ALLOW_PRIVATE_NETWORKS=127.0.0.0/8", "DAILYRILL_ADMIN_USERNAME=root", "DAILYRILL_ADMIN_PASSWORD=a long password",
		"DAILYRILL_SECRET_KEY=the same key for all of the servers")
	r.cmd.Stderr = r.logs
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.cmd.Process.Kill()
		r.cmd.Wait()
		if t.Failed() {
			t.Logf("%s:\n%s", r.base, r.logs)
		}
	})
	return r
}

func (r *replica) do(method, path, body string) (status int, answer string) {
	req, err := http.NewRequest(method, r.base+path, strings.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	req.Header.Set("Cookie", r.cookie)
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	for _, c := range res.Cookies() {
		if c.Value != "" {
			r.cookie = c.Name + "=" + c.Value
		}
	}
	return res.StatusCode, string(b)
}

func eventually(t *testing.T, what string, within time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(within); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not within %v: %s", within, what)
		}
	}
}

func TestReplicas(t *testing.T) {
	address := pgtest.URL(t)
	if address == "" {
		t.Skip("needs Postgres; see `make test-postgres`")
	}
	const feeds = 40
	var edition atomic.Int32
	edition.Store(1)
	var hits [feeds]atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var n int
		if _, err := fmt.Sscanf(r.URL.Path, "/feed/%d", &n); err != nil {
			http.NotFound(w, r)
			return
		}
		hits[n].Add(1)
		time.Sleep(20 * time.Millisecond)
		fmt.Fprint(w, `<rss version="2.0"><channel><title>Feed</title>`)
		for i := range edition.Load() {
			fmt.Fprintf(w, "<item><title>Story</title><guid>%d-%d</guid></item>", n, i)
		}
		fmt.Fprint(w, "</channel></rss>")
	}))
	defer site.Close()

	// All at once on an empty database.
	all := []*replica{startReplica(t, address), startReplica(t, address), startReplica(t, address)}
	for _, r := range all {
		eventually(t, "ready", 20*time.Second, func() bool { status, _ := r.do("GET", "/readyz", ""); return status == 200 })
	}
	if status, body := all[0].do("POST", "/api/v1/session", `{"username":"root","password":"a long password"}`); status != 200 {
		t.Fatal(status, body)
	}
	for _, r := range all[1:] {
		r.cookie = all[0].cookie
		if status, body := r.do("GET", "/api/v1/me", ""); status != 200 {
			t.Error("the session does not work on every server:", status, body)
		}
	}

	// Every step of a two-factor login can reach another server.
	var app struct{ Secret string }
	_, body := all[0].do("POST", "/api/v1/me/app", "")
	if err := json.Unmarshal([]byte(body), &app); err != nil {
		t.Fatal(err, body)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(app.Secret)
	if err != nil {
		t.Fatal(err, body)
	}
	step := auth.AppStep(time.Now())
	code := func(step int64) string { return fmt.Sprintf(`{"code":%q}`, auth.AppCode(secret, step)) }
	if status, body := all[1].do("POST", "/api/v1/me/app/confirm", code(step)); status != 200 {
		t.Fatal(status, body)
	}
	first, second, third := *all[0], *all[1], *all[2]
	first.cookie = ""
	if status, body := first.do("POST", "/api/v1/session", `{"username":"root","password":"a long password"}`); status != 202 {
		t.Fatal(status, body)
	}
	second.cookie = first.cookie
	if status, body := second.do("POST", "/api/v1/session/second-step", code(step+1)); status != 200 {
		t.Fatal(status, body)
	}
	third.cookie = second.cookie
	if status, body := third.do("GET", "/api/v1/me", ""); status != 200 {
		t.Fatal(status, body)
	}

	leaders := func() (list []*replica) {
		for _, r := range all {
			if r.cmd.ProcessState == nil && strings.Contains(r.logs.String(), "this server fetches the feeds") {
				list = append(list, r)
			}
		}
		return list
	}
	eventually(t, "a leader", 10*time.Second, func() bool { return len(leaders()) > 0 })
	leader := leaders()[0]
	var others []*replica
	for _, r := range all {
		if r != leader {
			others = append(others, r)
		}
	}

	// A browser on one server hears what another one fetched after a third was asked to.
	streamCtx, closeStream := context.WithCancel(ctx)
	defer closeStream()
	req, _ := http.NewRequestWithContext(streamCtx, "GET", others[0].base+"/api/v1/events", nil)
	req.Header.Set("Cookie", others[0].cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var heard atomic.Int32
	go func() {
		for lines := bufio.NewScanner(res.Body); lines.Scan(); {
			if strings.Contains(lines.Text(), `"new_articles":1`) {
				heard.Add(1)
			}
		}
	}()

	var opml strings.Builder
	opml.WriteString("<opml><body>")
	for i := range feeds {
		fmt.Fprintf(&opml, `<outline text="F" xmlUrl="%s/feed/%d"/>`, site.URL, i)
	}
	opml.WriteString("</body></opml>")
	if status, body := others[1].do("POST", "/api/v1/opml", opml.String()); status != 200 {
		t.Fatal(status, body)
	}
	db, err := sql.Open("pgx", address)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	articles := func() (n int) {
		if err := db.QueryRow("SELECT count(*) FROM articles").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	eventually(t, "every feed fetched", 20*time.Second, func() bool { return articles() == feeds })
	eventually(t, "the browser on another server heard of all", 5*time.Second, func() bool { return heard.Load() == feeds })
	for i := range hits {
		if n := hits[i].Load(); n != 1 {
			t.Errorf("feed %d was fetched %d times", i, n)
		}
	}

	// The leader dies in the middle of its work.
	edition.Store(2)
	refresh := func(r *replica) {
		t.Helper()
		if _, err := db.Exec("UPDATE feeds SET last_fetch_at = last_fetch_at - 60"); err != nil {
			t.Fatal(err)
		}
		if status, body := r.do("POST", "/api/v1/feeds/refresh", ""); status != 202 {
			t.Fatal(status, body)
		}
	}
	refresh(others[0])
	eventually(t, "the leader at work", 5*time.Second, func() bool { return articles() > feeds })
	leader.cmd.Process.Signal(syscall.SIGKILL)
	leader.cmd.Wait()
	eventually(t, "another server took over and finished", 15*time.Second, func() bool { return articles() == 2*feeds })
	if n := len(leaders()); n != 1 {
		t.Errorf("%d leaders", n)
	}

	// Guesses are counted across servers.
	for i := range 6 {
		want := 401
		if i == 5 {
			want = 429
		}
		status, body := others[i%2].do("POST", "/api/v1/session", `{"username":"root","password":"wrong"}`)
		if status != want {
			t.Errorf("guess %d: %d %s", i+1, status, body)
		}
	}

	// A normal stop hands over as well, and is quick although a browser is connected.
	leader = leaders()[0]
	rest := others[0]
	if rest == leader {
		rest = others[1]
	}
	began := time.Now()
	leader.cmd.Process.Signal(syscall.SIGTERM)
	if err := leader.cmd.Wait(); err != nil {
		t.Error("the leader did not stop cleanly:", err)
	}
	if took := time.Since(began); took > 8*time.Second {
		t.Errorf("stopping took %v", took)
	}
	edition.Store(3)
	refresh(rest)
	eventually(t, "the last server took over", 15*time.Second, func() bool { return articles() == 3*feeds })
	var got struct{ Feeds []struct{ Unread int } }
	_, body = rest.do("GET", "/api/v1/feeds", "")
	if err := json.Unmarshal([]byte(body), &got); err != nil || len(got.Feeds) != feeds || got.Feeds[0].Unread != 3 {
		t.Errorf("%v %.200s", err, body)
	}
}
