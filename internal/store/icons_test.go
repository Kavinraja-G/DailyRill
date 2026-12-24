package store

import (
	"errors"
	"testing"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
)

func TestIcons(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, bob := newUser(t, s, "ann", true), newUser(t, s, "bob", false)
	f := newFeed(t, s, ann.ID, "https://a.example/feed", nil)
	now := time.Now()
	needing := func(at time.Time) int { t.Helper(); return len(must(s.FeedsNeedingIcon(ctx, at, 10))) }

	if needing(now) != 0 {
		t.Error("a feed that never loaded has no site to ask yet")
	}
	save(t, s, f.ID, item("1", "a", now))
	if needing(now) != 1 {
		t.Error("a new feed needs an icon")
	}

	check(t, s.SaveIcon(ctx, f.ID, nil, now))
	if _, _, err := s.FeedIcon(ctx, ann.ID, f.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("no icon: %v", err)
	}
	if needing(now.Add(6*24*time.Hour)) != 0 || needing(now.Add(8*24*time.Hour)) != 1 {
		t.Error("a site without an icon is asked again after a week")
	}

	check(t, s.SaveIcon(ctx, f.ID, &feed.Icon{ContentType: "image/png", Data: []byte("one")}, now))
	icon, v1, err := s.FeedIcon(ctx, ann.ID, f.ID)
	check(t, err)
	if string(icon.Data) != "one" || icon.ContentType != "image/png" || v1 == "" || must(s.Feed(ctx, ann.ID, f.ID)).Icon != v1 {
		t.Errorf("got %+v version %q", icon, v1)
	}
	if _, _, err := s.FeedIcon(ctx, bob.ID, f.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("other user: %v", err)
	}
	if needing(now.Add(29*24*time.Hour)) != 0 || needing(now.Add(31*24*time.Hour)) != 1 {
		t.Error("an icon is refreshed monthly")
	}

	check(t, s.SaveIcon(ctx, f.ID, nil, now)) // the site was down
	check(t, s.SaveIcon(ctx, f.ID, &feed.Icon{ContentType: "image/png", Data: []byte("two")}, now))
	if _, v2, err := s.FeedIcon(ctx, ann.ID, f.ID); err != nil || v2 == v1 {
		t.Errorf("a new picture needs a new version: %q, %v", v2, err)
	}
	check(t, s.DeleteFeed(ctx, ann.ID, f.ID))
	if n := count(t, s, "SELECT count(*) FROM feed_icons"); n != 0 {
		t.Errorf("%d icons left behind", n)
	}
	if err := s.SaveIcon(ctx, f.ID, nil, now); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted feed: %v", err)
	}
}
