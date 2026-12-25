package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/auth"
	"github.com/Kavinraja-G/DailyRill/internal/config"
	"github.com/Kavinraja-G/DailyRill/internal/store"
)

var ctx = context.Background()

func stdin(t *testing.T, text string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	w.WriteString(text)
	w.Close()
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old; r.Close() })
}

// Uses the environment and standard input, so it cannot run in parallel.
func TestResetPassword(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DAILYRILL_DATA_DIR", dir)
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateUser(ctx, "root", "old", true); err != nil {
		t.Fatal(err)
	}
	bob, err := st.CreateUser(ctx, "bob", "old", false)
	if err != nil {
		t.Fatal(err)
	}
	off := true
	if _, err := st.UpdateUser(ctx, bob.ID, store.UserUpdate{Disabled: &off}); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		args  []string
		input string
		fails string
		admin bool
	}{
		{args: []string{"nobody"}, input: "long enough password\n", fails: "no user named"},
		{args: []string{"bob"}, input: "short\n", fails: "at least"},
		{args: []string{}, fails: "usage"},
		{args: []string{"bob"}, input: "long enough password\r\n"},
		{args: []string{"-admin", "BOB"}, input: "another long password", admin: true},
	} {
		if err := st.CreateSession(ctx, store.NewSession{TokenHash: []byte("s" + c.input), UserID: bob.ID, TTL: time.Hour}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AddApp(ctx, bob.ID, "locked", 1, []string{"code"}, []byte("s"+c.input)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AddPasskey(ctx, bob.ID, store.Passkey{CredentialID: []byte("id"), Credential: "{}"}, nil, nil); err != nil && !errors.Is(err, store.ErrConflict) {
			t.Fatal(err)
		}
		if err := st.LinkIdentity(ctx, bob.ID, "https://id.example", "someone"); err != nil {
			t.Fatal(err)
		}
		stdin(t, c.input)
		err := run(ctx, "reset-password", c.args)
		u, uerr := st.UserByName(ctx, bob.Username)
		if uerr != nil {
			t.Fatal(uerr)
		}
		if c.fails != "" {
			if err == nil || !strings.Contains(err.Error(), c.fails) || !u.Disabled || u.PasswordHash != "old" || !u.TwoFactor || !u.OIDCLinked {
				t.Errorf("%v: %v, %+v", c.args, err, u)
			}
			continue
		}
		ok, verr := auth.VerifyPassword(ctx, u.PasswordHash, strings.TrimRight(c.input, "\r\n"))
		if err != nil || verr != nil || !ok || u.Disabled || u.TwoFactor || u.OIDCLinked || u.IsAdmin != c.admin {
			t.Errorf("%v: %v, %v, %+v", c.args, err, verr, u)
		}
		if _, _, err := st.SessionUser(ctx, []byte("s"+c.input)); err == nil {
			t.Error("an old session survived")
		}
	}
}

func TestSecretKey(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, err := st.CreateUser(ctx, "root", "x", true)
	if err != nil {
		t.Fatal(err)
	}
	load := func(setting string) (*auth.SecretKey, string) {
		t.Helper()
		var log bytes.Buffer
		key, err := secretKey(ctx, &config.Config{DataDir: dir, SecretKey: setting}, st, slog.New(slog.NewTextHandler(&log, nil)))
		if err != nil {
			t.Fatal(err)
		}
		return key, log.String()
	}
	key, log := load("")
	if key == nil || log != "" {
		t.Fatal("no key was made:", log)
	}
	locked := key.LockApp([]byte("secret"), u.ID)
	if _, err := st.AddApp(ctx, u.ID, locked, 1, nil, nil); err != nil {
		t.Fatal(err)
	}
	again, log := load("")
	if got, err := again.UnlockApp(locked, u.ID); err != nil || string(got) != "secret" || log != "" {
		t.Errorf("after a restart: %q %v %s", got, err, log)
	}
	if _, log := load(strings.Repeat("another", 6)); !strings.Contains(log, "MISSING OR WRONG") {
		t.Error("nobody is told about a wrong key:", log)
	}
	if b, err := st.Backup(ctx); err != nil {
		t.Error(b, err)
	}
	if found, _ := filepath.Glob(dir + "/backups/*key*"); len(found) != 0 {
		t.Error("the key is among the backups:", found)
	}
}

func TestCommands(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DAILYRILL_DATA_DIR", dir)
	for _, cmd := range []string{"version", "help", "backup"} {
		if err := run(ctx, cmd, nil); err != nil {
			t.Errorf("%s: %v", cmd, err)
		}
	}
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	list, _, err := st.Backups()
	st.Close()
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if err := run(ctx, "restore", []string{dir + "/backups/" + list[0].Name}); err != nil {
		t.Error(err)
	}
	for cmd, args := range map[string][]string{"restore": nil, "nonsense": nil} {
		if run(ctx, cmd, args) == nil {
			t.Errorf("%s: no error", cmd)
		}
	}

	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	defer srv.Close()
	t.Setenv("DAILYRILL_LISTEN", strings.TrimPrefix(srv.URL, "http://"))
	if err := run(ctx, "healthcheck", nil); err != nil {
		t.Error(err)
	}
	status = http.StatusServiceUnavailable
	if run(ctx, "healthcheck", nil) == nil {
		t.Error("an unhealthy server passed")
	}
}

func TestConfiguredAdmin(t *testing.T) {
	t.Parallel()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	log := slog.New(slog.DiscardHandler)
	if err := createConfiguredAdmin(ctx, &config.Config{AdminUsername: "root", AdminPassword: "short"}, st, log); err == nil {
		t.Error("a short password was accepted")
	}
	for _, name := range []string{"root", "second"} { // only the first start creates one
		if err := createConfiguredAdmin(ctx, &config.Config{AdminUsername: name, AdminPassword: "long enough password"}, st, log); err != nil {
			t.Fatal(err)
		}
	}
	users, err := st.Users(ctx)
	if err != nil || len(users) != 1 || users[0].Username != "root" || !users[0].IsAdmin {
		t.Fatal(users, err)
	}
}

func TestImport(t *testing.T) {
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, err := st.CreateUser(ctx, "old", "hash", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateFeed(ctx, u.ID, "https://a.example/", "", nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "data.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(st.ExportUserData(ctx, u.ID, f, "test"), f.Close()); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	t.Setenv("DAILYRILL_DATA_DIR", dir)
	to, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer to.Close() // stays open: the server may run meanwhile
	if u, err = to.CreateUser(ctx, "new", "hash", true); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{}, {"new"}, {"nobody", path}, {"new", path + "x"}, {"new", dir + "/dailyrill.db"}} {
		if run(ctx, "import", args) == nil {
			t.Errorf("%q: no error", args)
		}
	}
	if err := run(ctx, "import", []string{"NEW", path}); err != nil {
		t.Fatal(err)
	}
	if feeds, err := to.Feeds(ctx, u.ID); err != nil || len(feeds) != 1 {
		t.Error(feeds, err)
	}
}
