package store

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/auth"
)

func login(t testing.TB, s *Store, uid int64, token string) {
	t.Helper()
	check(t, s.CreateSession(ctx, NewSession{TokenHash: []byte(token), UserID: uid, TTL: time.Hour, Browser: "Test " + token, Address: "192.0.2.1"}))
}

// loggedIn says which of the tokens still work.
func loggedIn(s *Store, tokens ...string) (live string) {
	for _, token := range tokens {
		if _, _, err := s.SessionUser(ctx, []byte(token)); err == nil {
			live += token
		}
	}
	return live
}

// once runs do many times at the same moment and returns how often it worked.
func once(t *testing.T, do func() error) int {
	t.Helper()
	var wg sync.WaitGroup
	var worked atomic.Int32
	for range 20 {
		wg.Go(func() {
			if err := do(); err == nil {
				worked.Add(1)
			} else if !errors.Is(err, ErrNotFound) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	return int(worked.Load())
}

func TestSecondFactor(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, bob := newUser(t, s, "ann", true), newUser(t, s, "bob", false)
	on := func(u User) bool { t.Helper(); return must(s.User(ctx, u.ID)).TwoFactor }
	login(t, s, ann.ID, "a")
	login(t, s, ann.ID, "b")
	login(t, s, bob.ID, "c")
	check(t, s.SavePending(ctx, "x", auth.Pending{Kind: "second", UserID: ann.ID, Expires: time.Now().Add(time.Minute)}, time.Now()))
	if on(ann) || !errors.Is(s.ReplaceRecoveryCodes(ctx, ann.ID, []string{"1"}), ErrNotFound) {
		t.Error("on from the start")
	}

	// Turning it on brings the codes and logs out other browsers.
	if first := must(s.AddApp(ctx, ann.ID, "locked", 100, []string{"1", "2", "3"}, []byte("a"))); !first || !on(ann) || on(bob) {
		t.Error("not turned on")
	}
	if live := loggedIn(s, "a", "b", "c"); live != "ac" {
		t.Errorf("still logged in: %s", live)
	}
	if _, err := s.Pending(ctx, "second", "x", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Error("someone who had only given the password can go on")
	}
	f := must(s.SecondFactor(ctx, ann.ID))
	if !f.App || f.RecoveryCodes != 3 || len(f.Passkeys) != 0 || must(s.AppSecret(ctx, ann.ID)) != "locked" {
		t.Errorf("%+v", f)
	}

	// Codes work once, and not after a later one.
	for step, want := range map[int64]int{101: 1} {
		if n := once(t, func() error { return s.UseAppStep(ctx, ann.ID, step) }); n != want {
			t.Errorf("a code worked %d times", n)
		}
	}
	for _, step := range []int64{100, 101, 99} {
		if err := s.UseAppStep(ctx, ann.ID, step); !errors.Is(err, ErrNotFound) {
			t.Errorf("step %d: %v", step, err)
		}
	}
	check(t, s.UseAppStep(ctx, ann.ID, 102))
	if n := once(t, func() error { return s.UseRecoveryCode(ctx, ann.ID, "2") }); n != 1 {
		t.Errorf("a recovery code worked %d times", n)
	}
	if !errors.Is(s.UseRecoveryCode(ctx, bob.ID, "1"), ErrNotFound) || !errors.Is(s.UseAppStep(ctx, bob.ID, 500), ErrNotFound) {
		t.Error("a code of someone else worked")
	}

	// A second way in changes nothing about the codes and logins.
	login(t, s, ann.ID, "d")
	h1, h2 := must(s.PasskeyHandle(ctx, ann.ID)), must(s.PasskeyHandle(ctx, ann.ID))
	if len(h1) != 32 || string(h1) != string(h2) || string(h1) == string(must(s.PasskeyHandle(ctx, bob.ID))) {
		t.Error("handles are not one random value for each user")
	}
	if first := must(s.AddPasskey(ctx, ann.ID, Passkey{Name: "Phone", CredentialID: []byte("id"), Credential: "{}"}, []string{"9"}, []byte("a"))); first {
		t.Error("turned on twice")
	}
	if _, err := s.AddPasskey(ctx, bob.ID, Passkey{CredentialID: []byte("id")}, nil, nil); !errors.Is(err, ErrConflict) {
		t.Errorf("the same passkey for two people: %v", err)
	}
	if f = must(s.SecondFactor(ctx, ann.ID)); f.RecoveryCodes != 2 || len(f.Passkeys) != 1 || f.Passkeys[0].Name != "Phone" || f.Passkeys[0].LastUsedAt != nil || loggedIn(s, "a", "d") != "ad" {
		t.Errorf("%+v", f)
	}
	u, handle, p, err := s.PasskeyOwner(ctx, []byte("id"))
	if err != nil || u.ID != ann.ID || string(handle) != string(h1) || p.Name != "Phone" {
		t.Errorf("%+v %+v %v", u, p, err)
	}
	if _, _, _, err := s.PasskeyOwner(ctx, []byte("other")); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
	if n := once(t, func() error { return s.UsePasskey(ctx, p, `{"counter":1}`) }); n != 1 {
		t.Errorf("a counter was moved %d times", n)
	}
	if f = must(s.SecondFactor(ctx, ann.ID)); f.Passkeys[0].LastUsedAt == nil {
		t.Error("the last use is not noted")
	}
	if !errors.Is(s.RemovePasskey(ctx, bob.ID, p.ID, nil), ErrNotFound) {
		t.Error("bob removed ann's passkey")
	}

	// It stays on until the last one is gone.
	check(t, s.RemoveApp(ctx, ann.ID, []byte("a")))
	if !on(ann) || loggedIn(s, "a", "d") != "ad" || !errors.Is(s.RemoveApp(ctx, ann.ID, nil), ErrNotFound) {
		t.Error("turned off too early")
	}
	check(t, s.ReplaceRecoveryCodes(ctx, ann.ID, []string{"5", "6"}))
	if !errors.Is(s.UseRecoveryCode(ctx, ann.ID, "1"), ErrNotFound) {
		t.Error("an old recovery code still works")
	}
	check(t, s.RemovePasskey(ctx, ann.ID, p.ID, []byte("a")))
	if on(ann) || loggedIn(s, "a", "d") != "a" || count(t, s, "SELECT count(*) FROM recovery_codes") != 0 {
		t.Error("not turned off completely")
	}

	// Help from the admin or the command line.
	must(s.AddApp(ctx, ann.ID, "locked", 1, []string{"1"}, nil))
	must(s.AddPasskey(ctx, ann.ID, Passkey{CredentialID: []byte("id"), Credential: "{}"}, nil, nil))
	login(t, s, ann.ID, "e")
	if u := must(s.UpdateUser(ctx, ann.ID, UserUpdate{NoTwoFactor: true})); u.TwoFactor || loggedIn(s, "e") != "" {
		t.Errorf("%+v", u)
	}
	for _, table := range []string{"app_codes", "passkeys", "recovery_codes"} {
		if n := count(t, s, "SELECT count(*) FROM "+table); n != 0 {
			t.Errorf("%d left in %s", n, table)
		}
	}
	for i := range maxPasskeys + 1 {
		_, err := s.AddPasskey(ctx, bob.ID, Passkey{CredentialID: fmt.Append(nil, i), Credential: "{}"}, []string{"1"}, nil)
		if (i < maxPasskeys) != (err == nil) || i == maxPasskeys && !errors.Is(err, ErrTooManyPasskeys) {
			t.Errorf("passkey %d: %v", i+1, err)
		}
	}
	check(t, s.DeleteUser(ctx, bob.ID))
}

func TestSessions(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, bob := newUser(t, s, "ann", true), newUser(t, s, "bob", false)
	for _, token := range []string{"a", "b", "c"} {
		login(t, s, ann.ID, token)
	}
	login(t, s, bob.ID, "z")
	list := must(s.Sessions(ctx, ann.ID))
	if len(list) != 3 || list[0].Browser != "Test c" || list[0].Address != "192.0.2.1" || time.Since(list[0].CreatedAt) > time.Minute {
		t.Fatalf("%+v", list)
	}
	_, x, err := s.SessionUser(ctx, []byte("a"))
	if err != nil || x.ID != list[2].ID || x.Browser != "Test a" {
		t.Errorf("%+v %v", x, err)
	}
	check(t, s.SawSession(ctx, x.ID, "192.0.2.9"))
	if x := must(s.Sessions(ctx, ann.ID)); x[2].Address != "192.0.2.9" && x[0].Address != "192.0.2.9" {
		t.Errorf("%+v", x)
	}
	if !errors.Is(s.EndSession(ctx, bob.ID, x.ID), ErrNotFound) {
		t.Error("bob logged ann out")
	}
	check(t, s.EndSession(ctx, ann.ID, x.ID))
	if live := loggedIn(s, "a", "b", "c", "z"); live != "bcz" {
		t.Errorf("logged in: %s", live)
	}
	// Logging in again in the same browser replaces its session.
	check(t, s.CreateSession(ctx, NewSession{TokenHash: []byte("d"), Replaces: []byte("b"), UserID: ann.ID, TTL: time.Hour}))
	check(t, s.EndOtherSessions(ctx, ann.ID, []byte("d")))
	if live := loggedIn(s, "a", "b", "c", "d", "z"); live != "dz" {
		t.Errorf("logged in: %s", live)
	}
}
