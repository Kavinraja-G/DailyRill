package store

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
)

func titles(t testing.TB, s *Store, uid int64) (out []string) {
	for _, a := range allArticles(t, s, uid) {
		out = append(out, a.Title)
	}
	slices.Sort(out)
	return out
}

func TestRemoveOldArticles(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, bob := newUser(t, s, "ann", true), newUser(t, s, "bob", false)
	yes, no := true, false
	now := time.Now()
	long := now.AddDate(-3, 0, 0) // published long ago, which must not matter
	names := []string{"read", "unread", "starred", "read again", "unstarred"}
	var items []feed.Item
	for _, n := range names {
		items = append(items, item(n, n, long))
	}
	f, other := newFeed(t, s, ann.ID, "https://a.example/", nil), newFeed(t, s, bob.ID, "https://a.example/", nil)
	save(t, s, f.ID, items...)
	save(t, s, other.ID, items...)
	id := map[string]int64{}
	for _, a := range allArticles(t, s, ann.ID) {
		id[a.Title] = a.ID
	}
	must(s.MarkRead(ctx, ann.ID, 0, 0, 1<<40))
	must(s.MarkRead(ctx, bob.ID, 0, 0, 1<<40))
	check(t, s.UpdateArticle(ctx, ann.ID, id["unread"], &no, nil))
	check(t, s.UpdateArticle(ctx, ann.ID, id["starred"], nil, &yes))
	check(t, s.UpdateArticle(ctx, ann.ID, id["unstarred"], nil, &yes))
	cursor, bobs := must(s.Changes(ctx, ann.ID, "", 100)).Cursor, must(s.Changes(ctx, bob.ID, "", 100)).Cursor

	if n := must(s.RemoveOldArticles(ctx, now.AddDate(10, 0, 0))); n != 0 {
		t.Fatalf("%d removed although nobody asked", n)
	}
	must(s.UpdateSettings(ctx, ann.ID, []byte(`{"remove_after_months":3}`)))
	if n := must(s.RemoveOldArticles(ctx, now.AddDate(0, 3, -2))); n != 0 {
		t.Fatalf("%d removed too early", n)
	}
	// Two years pass. Then one is read again, another loses its star.
	check(t, s.write(ctx, func(tx *txn) error {
		_, err := tx.ExecContext(ctx, "UPDATE articles SET read_at = ? WHERE read_at > 0", now.AddDate(-2, 0, 0).Unix())
		return err
	}))
	check(t, s.UpdateArticle(ctx, ann.ID, id["read"], &yes, nil)) // no change, so its time stays
	check(t, s.UpdateArticle(ctx, ann.ID, id["read again"], &no, nil))
	check(t, s.UpdateArticle(ctx, ann.ID, id["read again"], &yes, nil))
	check(t, s.UpdateArticle(ctx, ann.ID, id["unstarred"], nil, &no))
	if n := must(s.RemoveOldArticles(ctx, now)); n != 1 {
		t.Errorf("%d removed", n)
	}
	if got := titles(t, s, ann.ID); !slices.Equal(got, []string{"read again", "starred", "unread", "unstarred"}) {
		t.Errorf("left: %q", got)
	}
	if got := titles(t, s, bob.ID); len(got) != len(names) {
		t.Errorf("someone else lost articles: %q", got)
	}
	if n := count(t, s, "SELECT count(*) FROM article_contents"); n != 9 {
		t.Errorf("%d texts left", n)
	}
	if n := indexed(t, s, "read"); n != 4-1 {
		t.Errorf("%d entries in the search index", n)
	}
	c := must(s.Changes(ctx, ann.ID, cursor, 100))
	if !slices.Equal(c.RemovedArticleIDs, []int64{id["read"]}) {
		t.Errorf("clients hear that %v are gone", c.RemovedArticleIDs)
	}
	if c := must(s.Changes(ctx, bob.ID, bobs, 100)); len(c.RemovedArticleIDs) != 0 {
		t.Errorf("someone else hears of %v", c.RemovedArticleIDs)
	}

	// The feed still lists it, now with another text.
	items[0].Title, items[0].HTML = "changed", "changed"
	if n := save(t, s, f.ID, items...); n != 0 || len(allArticles(t, s, ann.ID)) != 4 {
		t.Error("a removed article came back")
	}
	age := func(days int) {
		t.Helper()
		check(t, s.write(ctx, func(tx *txn) error {
			_, err := tx.ExecContext(ctx, "UPDATE removed_articles SET seen_at = seen_at - ?", days*24*3600)
			return err
		}))
	}
	remembered := func() int { return count(t, s, "SELECT count(*) FROM removed_articles") }
	for range 3 { // listed all the time, so it is remembered for as long as that
		age(80)
		save(t, s, f.ID, items...)
	}
	age(80)
	save(t, s, f.ID, items[1:]...)
	if remembered() != 1 {
		t.Error("forgotten while the feed may still bring it back")
	}
	age(11)
	save(t, s, f.ID) // an empty feed is more likely broken than empty
	if remembered() != 1 {
		t.Error("forgotten because of an empty feed")
	}
	save(t, s, f.ID, items[1:]...)
	if remembered() != 0 {
		t.Error("remembered for good")
	}

	check(t, s.DeleteFeed(ctx, ann.ID, f.ID))
	check(t, s.DeleteUser(ctx, bob.ID))
}

// An article may be removed while its feed is being saved.
func TestRemovedWhileSaving(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	must(s.UpdateSettings(ctx, u.ID, []byte(`{"remove_after_months":1}`)))
	f := newFeed(t, s, u.ID, "https://a.example/", nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 150 {
			save(t, s, f.ID, item("1", fmt.Sprint(i), time.Now()), item("2", fmt.Sprint(i), time.Now()))
		}
	}()
	for {
		must(s.MarkRead(ctx, u.ID, 0, 0, 1<<40))
		must(s.RemoveOldArticles(ctx, time.Now().AddDate(0, 2, 0)))
		select {
		case <-done:
			if n := count(t, s, "SELECT count(*) FROM removed_articles"); n != 2 || len(allArticles(t, s, u.ID)) != 0 {
				t.Errorf("%d removed, %d left", n, len(allArticles(t, s, u.ID)))
			}
			return
		default:
		}
	}
}

func TestOldCursor(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	at := func(age time.Duration) string { return fmt.Sprintf("0.0.%d", time.Now().Add(-age).Unix()) }
	if _, err := s.Changes(ctx, u.ID, at(maxCursorAge-time.Hour), 10); err != nil {
		t.Error(err)
	}
	if _, err := s.Changes(ctx, u.ID, at(maxCursorAge+time.Hour), 10); !errors.Is(err, ErrOldCursor) {
		t.Error(err)
	}
}

// A year of a feed with ten articles every three days, and one that it lists for good.
func TestSizeSettles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		s, err := Open(ctx, dir) // a network connection would not work in here
		check(t, err)
		defer s.Close()
		u := newUser(t, s, "ann", true)
		must(s.UpdateSettings(ctx, u.ID, []byte(`{"remove_after_months":1}`)))
		f := newFeed(t, s, u.ID, "https://a.example/", nil)
		pages := func() int {
			return count(t, s, "SELECT page_count FROM pragma_page_count") - count(t, s, "SELECT freelist_count FROM pragma_freelist_count")
		}
		ever, halfway := 0, 0
		var listed []feed.Item
		pinned := item("pinned", "pinned", time.Now())
		for day := 0; day < 366; day += 3 {
			for i := range 10 {
				it := item(fmt.Sprintf("%d-%d", day, i), fmt.Sprintf("Story %d of day %d", i, day), time.Now())
				for w := range 200 {
					it.HTML += fmt.Sprintf(" word%d", (day*31+i*7+w)%5000)
				}
				it.Text = it.HTML
				listed = append([]feed.Item{it}, listed...)
			}
			listed = listed[:min(len(listed), 30)]
			ever += save(t, s, f.ID, append(slices.Clone(listed), pinned)...)
			must(s.MarkRead(ctx, u.ID, 0, 0, 1<<40))
			must(s.RemoveOldArticles(ctx, time.Now()))
			if day == 183 {
				halfway = pages()
			}
			time.Sleep(3 * 24 * time.Hour)
		}
		if ever != 1221 {
			t.Errorf("%d articles were new, so some came back", ever)
		}
		if n := len(allArticles(t, s, u.ID)); n > 120 {
			t.Errorf("%d articles are left", n)
		}
		if n := count(t, s, "SELECT count(*) FROM removed_articles"); n > 330 {
			t.Errorf("%d removed articles are remembered", n)
		}
		if end := pages(); end > halfway*110/100 {
			t.Errorf("grew from %d pages after half a year to %d after a year", halfway, end)
		} else {
			t.Logf("%d pages after half a year, %d after a year", halfway, end)
		}
	})
}
