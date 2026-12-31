package store

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/feed"
)

func ids(list []Article) []int64 {
	out := []int64{}
	for _, a := range list {
		out = append(out, a.ID)
	}
	return out
}

func TestArticlePaging(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	top := newFolder(t, s, u.ID, "top", nil)
	mid := newFolder(t, s, u.ID, "mid", &top.ID)
	low := newFolder(t, s, u.ID, "low", &mid.ID)
	empty := newFolder(t, s, u.ID, "empty", nil)
	feeds := []Feed{}
	for i, folder := range []*int64{&top.ID, &mid.ID, &low.ID, nil} {
		feeds = append(feeds, newFeed(t, s, u.ID, fmt.Sprintf("https://%d.example/", i), folder))
	}
	// Only three distinct times, so pages often split a tie.
	rng := rand.New(rand.NewPCG(1, 2))
	for _, f := range feeds {
		var items []feed.Item
		for i := range 23 {
			title := fmt.Sprintf("plain %d", i)
			if i%3 == 0 {
				title = fmt.Sprintf("apple %d", i)
			}
			items = append(items, item(fmt.Sprintf("%d-%d", f.ID, i), title, time.Unix(1_700_000_000+int64(rng.IntN(3)), 0)))
		}
		save(t, s, f.ID, items...)
	}
	for _, a := range allArticles(t, s, u.ID) {
		read, starred := rng.IntN(2) == 0, rng.IntN(3) == 0
		if read || starred {
			check(t, s.UpdateArticle(ctx, u.ID, a.ID, &read, &starred))
		}
	}
	all := allArticles(t, s, u.ID)
	if len(all) != 92 {
		t.Fatal(len(all))
	}

	scopes := map[string]struct {
		q  ArticleQuery
		in []int64
	}{
		"all":          {ArticleQuery{}, []int64{feeds[0].ID, feeds[1].ID, feeds[2].ID, feeds[3].ID}},
		"feed":         {ArticleQuery{FeedID: feeds[1].ID}, []int64{feeds[1].ID}},
		"folder tree":  {ArticleQuery{FolderID: top.ID}, []int64{feeds[0].ID, feeds[1].ID, feeds[2].ID}},
		"subfolder":    {ArticleQuery{FolderID: mid.ID}, []int64{feeds[1].ID, feeds[2].ID}},
		"empty folder": {ArticleQuery{FolderID: empty.ID}, nil},
	}
	filters := map[string]ArticleQuery{
		"": {}, "unread": {Unread: true}, "starred": {Starred: true}, "search": {Search: "apple"}, "search unread": {Search: "appl", Unread: true},
	}
	for scopeName, scope := range scopes {
		for filterName, filter := range filters {
			for _, oldest := range []bool{false, true} {
				q := filter
				q.FeedID, q.FolderID, q.Oldest = scope.q.FeedID, scope.q.FolderID, oldest
				var want []Article
				for _, a := range all {
					if slices.Contains(scope.in, a.FeedID) && !(q.Unread && a.Read) && !(q.Starred && !a.Starred) &&
						!(q.Search != "" && !strings.HasPrefix(a.Title, "apple")) {
						want = append(want, a)
					}
				}
				slices.SortFunc(want, func(a, b Article) int {
					c := cmp.Compare(a.ID, b.ID)
					if q.Search == "" {
						c = cmp.Or(a.PublishedAt.Compare(b.PublishedAt), c)
					}
					if !oldest {
						c = -c
					}
					return c
				})
				for _, limit := range []int{1, 7, 200} {
					if limit == 1 && scopeName != "folder tree" {
						continue
					}
					q.Limit, q.Cursor = limit, ""
					got := []int64{}
					for pages := 0; ; pages++ {
						list, next, err := s.Articles(ctx, u.ID, q)
						check(t, err)
						got = append(got, ids(list)...)
						if next == "" {
							break
						}
						if len(list) != limit || pages > 100 {
							t.Fatalf("short page %d before the end", len(list))
						}
						q.Cursor = next
					}
					if !slices.Equal(got, ids(want)) {
						t.Fatalf("%s %s oldest=%v limit=%d:\n got %v\nwant %v", scopeName, filterName, oldest, limit, got, ids(want))
					}
				}
			}
		}
	}

	for _, cursor := range []string{"x", "1", "1.2.3", "1.2x", " 1.2", "01.2", "99999999999999999999.1"} {
		if _, _, err := s.Articles(ctx, u.ID, ArticleQuery{Cursor: cursor, Limit: 1}); !errors.Is(err, ErrBadCursor) {
			t.Errorf("cursor %q: %v", cursor, err)
		}
	}
	for _, cursor := range []string{"x", "1", "1.2", "1.2.x", "1.2x.3", "01.2.3", "1.2.3.4", "..", "99999999999999999999.1.2"} {
		if _, err := s.Changes(ctx, u.ID, cursor, 1); !errors.Is(err, ErrBadCursor) {
			t.Errorf("changes cursor %q: %v", cursor, err)
		}
	}
}

func TestHostileSearch(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	f := newFeed(t, s, u.ID, "https://a.example/", nil)
	save(t, s, f.ID, item("1", "salt AND pepper NEAR the title:column", time.Now()), item("2", "unrelated words", time.Now()),
		item("3", "Crème brûlée in Node.js for Ελλάδα, हिन्दी и Ёлка", time.Now()))
	for _, c := range []struct {
		q    string
		want int
	}{
		{`"`, 0}, {`""""`, 0}, {"\x00", 0}, {"*", 0}, {"(", 0}, {"-", 0}, {"^", 0}, {":", 0},
		{`salt"`, 1}, {`"salt`, 1}, {"salt\x00pepper", 1}, {"salt AND pepper", 1}, {"salt OR unrelated", 0},
		{"NEAR(salt pepper)", 0}, {"NEAR", 1}, {"AND", 1}, {"NOT salt", 0}, {"title:column", 1}, {"title:salt", 0},
		{"{title author} : salt", 0}, {"nosuchcolumn:x", 0}, {"pep*", 1}, {"a + b", 0}, {"\xff\xfe", 0},
		{strings.Repeat("salt ", 40), 1},
		{"creme BRULEE", 1}, {"node.js", 1}, {"js.node", 0}, {"js node", 1}, {"node.j", 1}, {"ελλαδα", 1}, {"елка", 1}, {"हिन्दी", 1},
		{"''", 0}, {"' | 'salt", 1}, {"salt\\", 1}, {"salt:*", 1}, {"!salt", 1}, {strings.Repeat("x", 199), 0},
	} {
		list, _, err := s.Articles(ctx, u.ID, ArticleQuery{Search: c.q, Limit: 10})
		if err != nil {
			t.Errorf("%q: %v", c.q, err)
		} else if len(list) != c.want {
			t.Errorf("%q: %d results, want %d", c.q, len(list), c.want)
		}
	}
}

func TestMarkReadMaxID(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	folder := newFolder(t, s, u.ID, "d", nil)
	in := newFeed(t, s, u.ID, "https://a.example/", &folder.ID)
	out := newFeed(t, s, u.ID, "https://b.example/", nil)
	save(t, s, in.ID, item("1", "a", time.Now()))
	save(t, s, out.ID, item("2", "b", time.Now()))
	seen := int64(count(t, s, "SELECT max(id) FROM articles"))
	save(t, s, in.ID, item("3", "arrived later", time.Now()))
	for _, c := range []struct {
		feed, folder int64
		want         int64
		unread       int
	}{{folder: folder.ID, want: 1, unread: 2}, {feed: out.ID, want: 1, unread: 1}, {want: 0, unread: 1}} {
		n, _ := markRead(t, s, u.ID, c.feed, c.folder, seen)
		if got := count(t, s, "SELECT count(*) FROM articles WHERE is_read = 0"); n != c.want || got != c.unread {
			t.Errorf("%+v: marked %d, %d unread", c, n, got)
		}
	}
}

// A client that applies every page of /changes must end up with what the server has.
func TestChangesConverge(t *testing.T) {
	t.Parallel()
	for seed := range uint64(4) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			s := open(t)
			u := newUser(t, s, "ann", true)
			must(s.UpdateSettings(ctx, u.ID, []byte(`{"remove_after_months":1}`)))
			rng := rand.New(rand.NewPCG(seed, 7))
			client, cursor, limit := map[int64]Article{}, "", 1+int(seed)*2
			var feeds []int64
			next := 0
			page := func() bool {
				c, err := s.Changes(ctx, u.ID, cursor, limit)
				check(t, err)
				if len(c.Articles) > limit {
					t.Fatal("page too large")
				}
				for _, a := range c.Articles {
					client[a.ID] = a
				}
				maps.DeleteFunc(client, func(id int64, a Article) bool {
					return slices.Contains(c.DeletedFeedIDs, a.FeedID) || slices.Contains(c.RemovedArticleIDs, id)
				})
				cursor = c.Cursor
				return c.HasMore
			}
			converge := func(step int) {
				for i := 0; page(); i++ {
					if i > 1000 {
						t.Fatal("never finishes")
					}
				}
				want := map[int64]Article{}
				for _, a := range allArticles(t, s, u.ID) {
					want[a.ID] = a
				}
				if !maps.Equal(client, want) {
					t.Fatalf("seed %d step %d: client has %d articles, server %d", seed, step, len(client), len(want))
				}
			}
			anyArticle := func() int64 {
				list := allArticles(t, s, u.ID)
				if len(list) == 0 {
					return 0
				}
				return list[rng.IntN(len(list))].ID
			}
			for step := range 250 {
				switch op := rng.IntN(12); {
				case op == 0 || len(feeds) == 0:
					next++
					feeds = append(feeds, newFeed(t, s, u.ID, fmt.Sprintf("https://%d.example/", next), nil).ID)
				case op == 1 && rng.IntN(2) == 0:
					i := rng.IntN(len(feeds))
					check(t, s.DeleteFeed(ctx, u.ID, feeds[i]))
					feeds = slices.Delete(feeds, i, i+1)
				case op <= 4: // new and edited items
					var items []feed.Item
					for range 1 + rng.IntN(5) {
						guid := rng.IntN(12)
						items = append(items, item(fmt.Sprint(guid), fmt.Sprintf("v%d", rng.IntN(3)), time.Unix(1_700_000_000, 0)))
					}
					slices.SortFunc(items, func(a, b feed.Item) int { return cmp.Compare(a.GUID, b.GUID) })
					items = slices.CompactFunc(items, func(a, b feed.Item) bool { return a.GUID == b.GUID })
					save(t, s, feeds[rng.IntN(len(feeds))], items...)
				case op == 5:
					if id := anyArticle(); id != 0 {
						read, starred := rng.IntN(2) == 0, rng.IntN(2) == 0
						check(t, s.UpdateArticle(ctx, u.ID, id, &read, &starred))
					}
				case op == 6:
					_, _, err := s.MarkRead(ctx, u.ID, feeds[rng.IntN(len(feeds))], 0, anyArticle())
					check(t, err)
				case op == 7 && rng.IntN(4) == 0:
					converge(step)
				case op == 8 && rng.IntN(4) == 0:
					must(s.RemoveOldArticles(ctx, time.Now().AddDate(0, 2, 0)))
				case op == 7 && rng.IntN(20) == 0: // a new device, starting over
					client, cursor = map[int64]Article{}, ""
				default:
					page()
				}
			}
			converge(-1)
		})
	}
}

// Large updates run in several transactions, which must not skip or repeat articles.
func TestMarkReadInBatches(t *testing.T) {
	t.Parallel()
	s := open(t)
	u := newUser(t, s, "ann", true)
	other := newUser(t, s, "bob", false)
	f := newFeed(t, s, u.ID, "https://a.example/", nil)
	mine := newFeed(t, s, other.ID, "https://a.example/", nil)
	items := make([]feed.Item, 2*markBatch)
	for i := range items {
		items[i] = item(fmt.Sprint(i), "a", time.Now())
	}
	save(t, s, f.ID, items...)
	save(t, s, mine.ID, item("1", "b", time.Now()))
	var undo []int64
	for _, want := range []int64{2 * markBatch, 0} {
		n, changes := markRead(t, s, u.ID, 0, 0, math.MaxInt64)
		if n != want || len(changes) != int(want)/markBatch {
			t.Errorf("marked %d with changes %v, want %d", n, changes, want)
		}
		if n > 0 {
			undo = changes
		}
	}
	unread := func() int { return count(t, s, "SELECT count(*) FROM articles WHERE is_read = 0") }
	if unread() != 1 {
		t.Errorf("%d unread in total, want only the other user's", unread())
	}
	check(t, s.UndoMarkRead(ctx, u.ID, undo))
	if unread() != 2*markBatch+1 {
		t.Errorf("%d unread after undoing it", unread())
	}
}

func TestUndoMarkRead(t *testing.T) {
	t.Parallel()
	s := open(t)
	u, other := newUser(t, s, "ann", true), newUser(t, s, "bob", false)
	f := newFeed(t, s, u.ID, "https://a.example/", nil)
	for _, title := range []string{"read before", "marked", "starred since", "read again since"} {
		save(t, s, f.ID, item(title, title, time.Now()))
	}
	id := map[string]int64{}
	for _, a := range allArticles(t, s, u.ID) {
		id[a.Title] = a.ID
	}
	yes, no := true, false
	set := func(title string, read, starred *bool) {
		t.Helper()
		check(t, s.UpdateArticle(ctx, u.ID, id[title], read, starred))
	}
	set("read before", &yes, nil)
	n, changes := markRead(t, s, u.ID, 0, 0, math.MaxInt64)
	if n != 3 || len(changes) != 1 {
		t.Fatal(n, changes)
	}
	set("starred since", nil, &yes)
	set("read again since", &no, nil)
	set("read again since", &yes, nil)
	before := must(s.Changes(ctx, u.ID, "", 100)).Cursor

	check(t, s.UndoMarkRead(ctx, other.ID, changes))
	if n := count(t, s, "SELECT count(*) FROM articles WHERE is_read = 0"); n != 0 {
		t.Error("another user could undo it")
	}
	for range 2 { // the second time changes nothing
		check(t, s.UndoMarkRead(ctx, u.ID, changes))
		if n := count(t, s, "SELECT count(*) FROM articles WHERE is_read = 0 AND read_at = 0 AND title = 'marked'"); n != 1 || count(t, s, "SELECT count(*) FROM articles WHERE is_read = 1") != 3 {
			t.Error("not exactly the marked article became unread")
		}
	}
	if c := must(s.Changes(ctx, u.ID, before, 100)); len(c.Articles) != 1 || c.Articles[0].ID != id["marked"] || c.Articles[0].Read {
		t.Errorf("syncing clients hear of %+v", c.Articles)
	}
}
