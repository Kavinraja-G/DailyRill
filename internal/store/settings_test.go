package store

import (
	"errors"
	"testing"
)

func TestSettings(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, bob := newUser(t, s, "ann", true), newUser(t, s, "bob", false)
	if got := must(s.Settings(ctx, ann.ID)); got != defaultSettings {
		t.Errorf("a new user has %+v", got)
	}
	want := defaultSettings
	want.Theme, want.UnreadOnly = "light", false
	if got := must(s.UpdateSettings(ctx, ann.ID, []byte(`{"theme":"light","unread_only":false}`))); got != want {
		t.Errorf("after a change %+v", got)
	}
	want.TextSize, want.RemoveAfterMonths = 1.4, 3
	must(s.UpdateSettings(ctx, ann.ID, []byte(`{"text_size":1.4,"remove_after_months":3}`)))
	if got := must(s.Settings(ctx, ann.ID)); got != want {
		t.Errorf("after two changes %+v", got)
	}
	for _, bad := range []string{``, `[]`, `"x"`, `{"theme":"pink"}`, `{"theme":1}`, `{"accent":"red"}`, `{"accent":"#12345g"}`, `{"view":""}`,
		`{"text_size":99}`, `{"remove_after_months":2}`, `{"remove_after_months":-1}`, `{"typo":1}`, `{"theme":"dark","view":"no"}`} {
		if _, err := s.UpdateSettings(ctx, ann.ID, []byte(bad)); !errors.Is(err, ErrBadSettings) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if got := must(s.Settings(ctx, ann.ID)); got != want {
		t.Errorf("a refused change left %+v", got)
	}
	if got := must(s.Settings(ctx, bob.ID)); got != defaultSettings {
		t.Errorf("someone else's settings became %+v", got)
	}

	// Written by a newer version while both run.
	check(t, s.write(ctx, func(tx *txn) error {
		_, err := tx.ExecContext(ctx, `UPDATE users SET settings = '{"theme":"system","future":true}' WHERE id = ?`, bob.ID)
		return err
	}))
	if got := must(s.UpdateSettings(ctx, bob.ID, []byte(`{"view":"grid"}`))); got.Theme != "system" || got.View != "grid" {
		t.Errorf("got %+v", got)
	}
	if count(t, s, `SELECT count(*) FROM users WHERE settings LIKE '%"future":true%'`) != 1 {
		t.Error("a setting this version does not know was lost")
	}
	if _, err := s.UpdateSettings(ctx, 999, []byte(`{}`)); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
}
