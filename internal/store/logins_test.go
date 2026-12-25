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
	try := func(key string) time.Duration { t.Helper(); return must(s.Attempt(ctx, key, PasswordLimits, now)) }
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
	now = now.Add(PasswordLimits.Forget + time.Second)
	if try("c") != 0 || count(t, s, "SELECT count(*) FROM login_attempts") != 1 {
		t.Error("old failures are not cleared away")
	}

	// Many at once, as from an attacker with parallel requests.
	var wg sync.WaitGroup
	passed := make(chan bool, 50)
	for range 50 {
		wg.Go(func() {
			if wait, err := s.Attempt(ctx, "parallel", PasswordLimits, now); err != nil {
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

func TestSecondStepLimits(t *testing.T) {
	t.Parallel()
	s := open(t)
	start := time.Unix(1_000_000, 0)
	// Guessing on and on, or pausing after some guesses until they are forgotten.
	for _, pause := range []int{5, 10, 14, 17, 1000} {
		guesses, now := 0, start
		for now.Before(start.Add(365 * 24 * time.Hour)) {
			wait := must(s.Attempt(ctx, fmt.Sprint("pause", pause), SecondStepLimits, now))
			if wait > SecondStepLimits.MaxWait {
				t.Fatalf("waits %v", wait)
			}
			if wait == 0 {
				guesses++
			} else if now = now.Add(wait); guesses%pause == 0 {
				now = now.Add(SecondStepLimits.Forget)
			}
		}
		// Three codes are valid at any time, of a million.
		if chance := float64(guesses) * 3 / 1e6; guesses < 50 || chance > 0.0015 {
			t.Errorf("pausing after %d: %d guesses in a year hit a code with a chance of %.4f", pause, guesses, chance)
		}
	}
	// Password guesses are forgotten on time beside that.
	now := start.Add(400 * 24 * time.Hour)
	must(s.Attempt(ctx, "second step", SecondStepLimits, now))
	must(s.Attempt(ctx, "password", PasswordLimits, now))
	must(s.Attempt(ctx, "x", PasswordLimits, now.Add(2*time.Hour)))
	if n := count(t, s, "SELECT count(*) FROM login_attempts WHERE forget_at < ?", now.Add(2*time.Hour).Unix()); n != 0 || count(t, s, "SELECT count(*) FROM login_attempts") < 2 {
		t.Errorf("%d old ones are remembered", n)
	}
}

func TestPending(t *testing.T) {
	t.Parallel()
	s := open(t)
	now := time.Now().Truncate(time.Second)
	want := auth.Pending{Kind: "a", UserID: 7, Data: "data", Expires: now.Add(time.Minute)}
	check(t, s.SavePending(ctx, "token", want, now))
	if count(t, s, "SELECT count(*) FROM pending WHERE key = 'token'") != 0 {
		t.Error("the token is stored readably")
	}
	if got := must(s.Pending(ctx, "a", "token", now)); got != want {
		t.Errorf("got %+v", got)
	}
	for _, c := range []struct {
		kind, token string
		at          time.Time
	}{{"b", "token", now}, {"a", "other", now}, {"a", "token", want.Expires}} {
		if _, err := s.Pending(ctx, c.kind, c.token, c.at); !errors.Is(err, ErrNotFound) {
			t.Errorf("%+v: %v", c, err)
		}
		if _, err := s.TakePending(ctx, c.kind, c.token, c.at); !errors.Is(err, ErrNotFound) {
			t.Errorf("take %+v: %v", c, err)
		}
	}
	var wg sync.WaitGroup
	got := make(chan auth.Pending, 10)
	for range 10 {
		wg.Go(func() {
			if p, err := s.TakePending(ctx, "a", "token", now); err == nil {
				got <- p
			} else if !errors.Is(err, ErrNotFound) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(got) != 1 || <-got != want {
		t.Error("not taken exactly once")
	}

	// Expired ones go, and there is an upper limit, which each kind has for itself.
	other := auth.Pending{Kind: "b", Data: "x", Expires: now.Add(10 * time.Second)}
	check(t, s.SavePending(ctx, "other", other, now))
	check(t, s.SavePending(ctx, "old", want, now))
	check(t, s.write(ctx, func(tx *txn) error {
		for i := range maxPending {
			if _, err := tx.ExecContext(ctx, "INSERT INTO pending (key, kind, user_id, data, expires_at) VALUES (?, 'a', 0, '', ?)", fmt.Sprint(i), now.Unix()+100+int64(i)); err != nil {
				return err
			}
		}
		return nil
	}))
	check(t, s.SavePending(ctx, "new", auth.Pending{Kind: "a", Expires: now.Add(time.Hour)}, now))
	if n := count(t, s, "SELECT count(*) FROM pending WHERE kind = 'a'"); n != maxPending {
		t.Errorf("%d are kept", n)
	}
	if _, err := s.Pending(ctx, "a", "new", now); err != nil {
		t.Error("the newest was dropped")
	}
	if _, err := s.Pending(ctx, "a", "old", now); err == nil {
		t.Error("the oldest was kept")
	}
	if got := must(s.Pending(ctx, "b", "other", now)); got != other {
		t.Errorf("a flood of one kind reached another: %+v", got)
	}
	check(t, s.SavePending(ctx, "last", want, now.Add(24*time.Hour)))
	if n := count(t, s, "SELECT count(*) FROM pending WHERE kind = 'a'"); n != 1 {
		t.Errorf("%d are left after a day", n)
	}
}
