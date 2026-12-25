package store

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/auth"
)

func TestAttempts(t *testing.T) {
	t.Parallel()
	s := open(t)
	now := time.Unix(1_000_000, 0)
	try := func(key string) time.Duration { t.Helper(); return must(s.Attempt(ctx, key, now)) }
	for range 5 {
		if wait := try("a"); wait != 0 {
			t.Fatalf("locked too early: %v", wait)
		}
	}
	for _, want := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute} {
		for range 3 { // waiting does not get longer by trying
			if wait := try("a"); wait != want {
				t.Fatalf("wait %v, want %v", wait, want)
			}
		}
		now = now.Add(want)
		if wait := try("a"); wait != 0 {
			t.Fatalf("still locked: %v", wait)
		}
	}
	if try("b") != 0 {
		t.Error("another key is locked")
	}
	check(t, s.ForgetAttempts(ctx, "a"))
	for range 5 {
		if try("a") != 0 {
			t.Error("a correct password did not reset the count")
		}
	}
	now = now.Add(forgetFailures + time.Second)
	if try("c") != 0 || count(t, s, "SELECT count(*) FROM login_attempts") != 1 {
		t.Error("old failures are not cleared away")
	}

	// Many at once, as from an attacker with parallel requests.
	var wg sync.WaitGroup
	passed := make(chan bool, 50)
	for range 50 {
		wg.Go(func() {
			if wait, err := s.Attempt(ctx, "parallel", now); err != nil {
				t.Error(err)
			} else if wait == 0 {
				passed <- true
			}
		})
	}
	wg.Wait()
	if len(passed) != freeFailures {
		t.Errorf("%d parallel guesses passed", len(passed))
	}
}

func TestPendingLogins(t *testing.T) {
	t.Parallel()
	s := open(t)
	now := time.Now().Truncate(time.Second)
	want := auth.PendingLogin{Nonce: "n", Verifier: "v", LinkUserID: 7, Expires: now.Add(time.Minute)}
	check(t, s.SavePending(ctx, "state", want, now))
	if count(t, s, "SELECT count(*) FROM oidc_logins WHERE state = 'state'") != 0 {
		t.Error("the state is stored readably")
	}
	var wg sync.WaitGroup
	got := make(chan auth.PendingLogin, 10)
	for range 10 {
		wg.Go(func() {
			if p, err := s.TakePending(ctx, "state"); err == nil {
				got <- p
			} else if !errors.Is(err, ErrNotFound) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(got) != 1 {
		t.Fatalf("taken %d times", len(got))
	}
	if p := <-got; !p.Expires.Equal(want.Expires) || p.Nonce != "n" || p.Verifier != "v" || p.LinkUserID != 7 {
		t.Errorf("got %+v", p)
	}

	// Expired ones go, and there is an upper limit.
	check(t, s.SavePending(ctx, "old", want, now))
	check(t, s.write(ctx, func(tx *txn) error {
		for i := range maxPendingLogins {
			if _, err := tx.ExecContext(ctx, "INSERT INTO oidc_logins VALUES (?, '', '', 0, ?)", fmt.Sprint(i), now.Unix()+100+int64(i)); err != nil {
				return err
			}
		}
		return nil
	}))
	check(t, s.SavePending(ctx, "new", auth.PendingLogin{Expires: now.Add(time.Hour)}, now))
	if n := count(t, s, "SELECT count(*) FROM oidc_logins"); n != maxPendingLogins {
		t.Errorf("%d logins kept", n)
	}
	if _, err := s.TakePending(ctx, "new"); err != nil {
		t.Error("the newest was dropped")
	}
	if _, err := s.TakePending(ctx, "old"); err == nil {
		t.Error("the oldest was kept")
	}
	check(t, s.SavePending(ctx, "last", want, now.Add(24*time.Hour)))
	if n := count(t, s, "SELECT count(*) FROM oidc_logins"); n != 1 {
		t.Errorf("%d logins after a day", n)
	}
}
