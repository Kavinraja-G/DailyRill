package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
)

// Settings are what a user chose. They belong to the account, so that they
// follow it into every browser.
type Settings struct {
	Theme      string  `json:"theme"`
	Accent     string  `json:"accent"`
	View       string  `json:"view"`
	UnreadOnly bool    `json:"unread_only"`
	Typeface   string  `json:"typeface"`
	TextSize   float64 `json:"text_size"` // in rem
	TextWidth  string  `json:"text_width"`
	// RemoveAfterMonths is how long read articles stay; 0 means for good.
	RemoveAfterMonths int `json:"remove_after_months"`
}

var defaultSettings = Settings{Theme: "dark", Accent: "#1c62c4", View: "list", UnreadOnly: true,
	Typeface: "serif", TextSize: 1.125, TextWidth: "medium"}

var ErrBadSettings = errors.New("these settings are not valid")

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// with returns the settings after the changes in a JSON object.
func (s Settings) with(changes []byte) (Settings, error) {
	dec := json.NewDecoder(bytes.NewReader(changes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return s, fmt.Errorf("%w: %v", ErrBadSettings, err)
	}
	return s, s.check()
}

func (s Settings) check() error {
	for _, c := range []struct {
		ok   bool
		name string
	}{
		{slices.Contains([]string{"dark", "light", "system"}, s.Theme), "theme"},
		{hexColor.MatchString(s.Accent), "accent"},
		{slices.Contains([]string{"list", "grid"}, s.View), "view"},
		{slices.Contains([]string{"serif", "sans"}, s.Typeface), "typeface"},
		{s.TextSize >= 0.75 && s.TextSize <= 3, "text_size"},
		{slices.Contains([]string{"narrow", "medium", "wide"}, s.TextWidth), "text_width"},
		{slices.Contains([]int{0, 1, 3, 6, 12}, s.RemoveAfterMonths), "remove_after_months"},
	} {
		if !c.ok {
			return fmt.Errorf("%w: %s", ErrBadSettings, c.name)
		}
	}
	return nil
}

// Only what a user changed is stored; the rest are the defaults.
func parseSettings(stored string) (Settings, error) {
	s := defaultSettings
	return s, json.Unmarshal([]byte(stored), &s)
}

func (s *Store) Settings(ctx context.Context, userID int64) (Settings, error) {
	var stored string
	if err := s.r.QueryRowContext(ctx, "SELECT settings FROM users WHERE id = ?", userID).Scan(&stored); err != nil {
		return Settings{}, translate(err)
	}
	return parseSettings(stored)
}

// UpdateSettings changes the settings named in a JSON object and keeps the others.
func (s *Store) UpdateSettings(ctx context.Context, userID int64, changes []byte) (out Settings, err error) {
	err = s.write(ctx, func(tx *txn) error {
		var stored string
		if err := tx.QueryRowContext(ctx, "SELECT settings FROM users WHERE id = ?", userID).Scan(&stored); err != nil {
			return err
		}
		if out, err = parseSettings(stored); err != nil {
			return err
		}
		if out, err = out.with(changes); err != nil {
			return err
		}
		// Merged as they are, so that settings from a newer version survive.
		all := map[string]json.RawMessage{}
		if err := errors.Join(json.Unmarshal([]byte(stored), &all), json.Unmarshal(changes, &all)); err != nil {
			return err
		}
		merged, err := json.Marshal(all)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE users SET settings = ? WHERE id = ?", string(merged), userID)
		return err
	})
	return out, err
}
