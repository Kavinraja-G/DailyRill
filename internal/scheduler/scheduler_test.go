package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/events"
	"github.com/Kavinraja-G/DailyRill/internal/feed"
	"github.com/Kavinraja-G/DailyRill/internal/store"
)

var ctx = context.Background()

type fakeFetcher struct {
	mu                  sync.Mutex
	takes               time.Duration // fake time, inside synctest
	err                 error
	calls               map[string][]time.Time
	icons               []string
	active              map[string]int // by host and by URL
	total, peak         int
	peakHost, peakByURL int
}

func (f *fakeFetcher) Fetch(ctx context.Context, r feed.Request) (*feed.Result, error) {
	host := hostOf(r.URL)
	f.mu.Lock()
	if f.calls == nil {
		f.calls, f.active = map[string][]time.Time{}, map[string]int{}
	}
	f.calls[r.URL] = append(f.calls[r.URL], time.Now())
	f.total++
	f.active[host]++
	f.active[r.URL]++
	f.peak, f.peakHost, f.peakByURL = max(f.peak, f.total), max(f.peakHost, f.active[host]), max(f.peakByURL, f.active[r.URL])
	takes, err := f.takes, f.err
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.total--
		f.active[host]--
		f.active[r.URL]--
	}()
	select {
	case <-time.After(takes):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	return &feed.Result{Feed: &feed.Parsed{Title: "T", Items: []feed.Item{{GUID: "1", Title: "one"}}}}, nil
}

func (f *fakeFetcher) Icon(_ context.Context, site string) (*feed.Icon, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.icons = append(f.icons, site)
	if strings.Contains(site, "plain") {
		return nil, nil
	}
	return &feed.Icon{ContentType: "image/png", Data: []byte(site)}, nil
}

func (f *fakeFetcher) count(url string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls[url])
}

type env struct {
	*Scheduler
	dir   string
	st    *store.Store
	bus   *events.Bus
	fetch *fakeFetcher
	user  store.User
}

func setup(t *testing.T, workers int) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(ctx, "ann", "", true)
	if err != nil {
		t.Fatal(err)
	}
	f, bus := &fakeFetcher{}, events.NewBus()
	return &env{New(st, f, bus, slog.New(slog.DiscardHandler), workers), dir, st, bus, f, u}
}

// add puts feeds in the store that are due at once.
func (e *env) add(t *testing.T, userID int64, urls ...string) {
	t.Helper()
	for _, url := range urls {
		f, err := e.st.CreateFeed(ctx, userID, url, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.st.QueueFeeds(ctx, userID, f.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *env) feeds(t *testing.T) []store.Feed {
	t.Helper()
	list, err := e.st.Feeds(ctx, e.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// bubble runs fn with a fake clock and a running scheduler.
func bubble(t *testing.T, workers int, fn func(t *testing.T, e *env, start func() (stop func()))) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := setup(t, workers)
		defer e.st.Close()
		var stops []func()
		defer func() {
			for _, stop := range stops {
				stop()
			}
		}()
		fn(t, e, func() func() {
			ctx, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() { e.Run(ctx); close(done) }()
			stop := sync.OnceFunc(func() { cancel(); <-done })
			stops = append(stops, stop)
			return stop
		})
	})
}

func TestLimits(t *testing.T) {
	bubble(t, 3, func(t *testing.T, e *env, start func() func()) {
		var urls []string
		for i := range 8 {
			urls = append(urls, fmt.Sprintf("https://one.example/%d", i))
		}
		for i := range 4 {
			urls = append(urls, fmt.Sprintf("https://%d.example/", i))
		}
		e.add(t, e.user.ID, urls...)
		e.fetch.takes = time.Second
		start()
		time.Sleep(10 * time.Second) // less than a poll: finished workers pull the next feed
		for _, url := range urls {
			if n := e.fetch.count(url); n != 1 {
				t.Errorf("%s fetched %d times", url, n)
			}
		}
		if e.fetch.peak != 3 || e.fetch.peakHost != perHost {
			t.Errorf("peak %d workers, %d on one host", e.fetch.peak, e.fetch.peakHost)
		}
	})
}

// With a full disk, a feed stays due. That must not turn into an attack on its website.
func TestSavingFails(t *testing.T) {
	bubble(t, 8, func(t *testing.T, e *env, start func() func()) {
		const url = "https://a.example/"
		e.add(t, e.user.ID, url)
		db, err := sql.Open("sqlite", e.dir+"/dailyrill.db?_pragma=busy_timeout(5000)")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		run := func(q string) {
			t.Helper()
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		run("CREATE TRIGGER full BEFORE UPDATE ON feeds BEGIN SELECT RAISE(FAIL, 'database or disk is full'); END")
		e.fetch.takes = time.Second
		start()
		time.Sleep(10 * time.Minute)
		if n := e.fetch.count(url); n < 5 || n > 11 {
			t.Errorf("fetched %d times in ten minutes", n)
		}
		run("DROP TRIGGER full")
		time.Sleep(2 * time.Minute)
		if f := e.feeds(t)[0]; f.LastFetchAt == nil || f.Unread != 1 {
			t.Errorf("not saved after there was room again: %+v", f)
		}
	})
}

// Every message makes each open page load its lists again.
func TestNewsOnlyIfSomethingChanged(t *testing.T) {
	bubble(t, 8, func(t *testing.T, e *env, start func() func()) {
		const url = "https://plain.example/" // has no icon, which would be news as well
		news, cancel := e.bus.Subscribe(e.user.ID)
		defer cancel()
		e.add(t, e.user.ID, url)
		start()
		expect := func(what string, wait time.Duration, fetches, messages int) {
			t.Helper()
			before := e.fetch.count(url)
			time.Sleep(wait)
			if fetched := e.fetch.count(url) - before; fetched < fetches {
				t.Fatalf("%s: fetched only %d times", what, fetched)
			}
			got := 0
			for len(news) > 0 {
				<-news
				got++
			}
			if got != messages {
				t.Errorf("%s: %d messages, want %d", what, got, messages)
			}
		}
		fail := func(err error) {
			e.fetch.mu.Lock()
			e.fetch.err = err
			e.fetch.mu.Unlock()
		}
		expect("the first fetch", time.Minute, 1, 1)
		expect("nothing new", 24*time.Hour, 3, 0)
		fail(errors.New("the site is down"))
		expect("starts to fail", 10*time.Hour, 2, 1)
		fail(errors.New("the site is gone"))
		expect("fails in another way", 12*time.Hour, 1, 1)
		fail(nil)
		expect("works again", 24*time.Hour, 1, 1)
	})
}

func TestNoOverlapAndWake(t *testing.T) {
	bubble(t, 8, func(t *testing.T, e *env, start func() func()) {
		const slow = "https://a.example/"
		e.fetch.takes = time.Minute
		start()
		synctest.Wait()
		e.add(t, e.user.ID, slow)
		synctest.Wait()
		if e.fetch.count(slow) != 0 {
			t.Fatal("fetched without a tick or a wake")
		}
		e.Wake()
		e.Wake() // never blocks
		synctest.Wait()
		if e.fetch.count(slow) != 1 {
			t.Fatal("Wake did not start the fetch")
		}
		for range 5 { // ask again while it runs; ticks pass too
			if err := e.st.QueueFeeds(ctx, e.user.ID, 0); err != nil {
				t.Fatal(err)
			}
			e.Wake()
			time.Sleep(9 * time.Second)
		}
		time.Sleep(5 * time.Minute)
		if e.fetch.peakByURL != 1 || e.fetch.count(slow) != 1 {
			t.Errorf("%d at once, %d fetches", e.fetch.peakByURL, e.fetch.count(slow))
		}
	})
}

func TestBackoff(t *testing.T) {
	for name, c := range map[string]struct {
		err   error
		waits []time.Duration // least gap before each retry
	}{
		"doubles":            {errors.New("down"), []time.Duration{30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour}},
		"retry-after":        {&feed.StatusError{Code: 429, RetryAfter: 3 * time.Hour}, []time.Duration{3 * time.Hour, 3 * time.Hour, 3 * time.Hour, 4 * time.Hour}},
		"retry-after capped": {&feed.StatusError{Code: 503, RetryAfter: 100 * time.Hour}, []time.Duration{24 * time.Hour}},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, 2, func(t *testing.T, e *env, start func() func()) {
				const url = "https://a.example/"
				e.add(t, e.user.ID, url)
				e.fetch.err = c.err
				start()
				for i := range len(c.waits) + 1 {
					f := e.feeds(t)[0]
					for end := time.Now().Add(48 * time.Hour); f.ErrorCount <= i && time.Now().Before(end); f = e.feeds(t)[0] {
						time.Sleep(time.Minute)
					}
					if f.ErrorCount != i+1 || f.LastError != c.err.Error() {
						t.Fatalf("after %d failures: %+v", i+1, f)
					}
				}
				calls := e.fetch.calls[url]
				for i, least := range c.waits {
					// Up to 10% jitter, and the next poll.
					if gap := calls[i+1].Sub(calls[i]); gap < least-time.Second || gap > least+least/10+pollEvery+time.Second {
						t.Errorf("retry %d after %v, want about %v", i+1, gap, least)
					}
				}
			})
		})
	}
}

func TestShutdownRecordsNothing(t *testing.T) {
	bubble(t, 2, func(t *testing.T, e *env, start func() func()) {
		e.add(t, e.user.ID, "https://a.example/", "https://b.example/", "https://c.example/")
		e.fetch.takes = time.Hour
		stop := start()
		synctest.Wait()
		stop() // Run must return with workers in flight
		if e.fetch.peak != 2 || e.fetch.total != 0 {
			t.Fatalf("peak %d, still running %d", e.fetch.peak, e.fetch.total)
		}
		for _, f := range e.feeds(t) {
			if f.ErrorCount != 0 || f.LastError != "" || f.LastFetchAt != nil {
				t.Errorf("shutdown was recorded: %+v", f)
			}
		}
	})
}

func TestDisabledUsersSkipped(t *testing.T) {
	bubble(t, 2, func(t *testing.T, e *env, start func() func()) {
		bob, err := e.st.CreateUser(ctx, "bob", "", false)
		if err != nil {
			t.Fatal(err)
		}
		e.add(t, bob.ID, "https://bob.example/")
		e.add(t, e.user.ID, "https://ann.example/")
		disabled := true
		if _, err := e.st.UpdateUser(ctx, bob.ID, store.UserUpdate{Disabled: &disabled}); err != nil {
			t.Fatal(err)
		}
		start()
		time.Sleep(time.Hour)
		if e.fetch.count("https://bob.example/") != 0 || e.fetch.count("https://ann.example/") == 0 {
			t.Error("wrong feeds fetched")
		}
	})
}

func TestSubscribe(t *testing.T) {
	t.Parallel()
	e := setup(t, 1)
	defer e.st.Close()
	e.fetch.err = errors.New("no feed here")
	_, err := e.Subscribe(ctx, e.user.ID, "https://a.example/", "", nil)
	var fe *FetchError
	if !errors.As(err, &fe) || len(e.feeds(t)) != 0 {
		t.Fatalf("failed fetch: %v, %d feeds left", err, len(e.feeds(t)))
	}
	e.fetch.err = nil
	folder := int64(99)
	if _, err := e.Subscribe(ctx, e.user.ID, "https://a.example/", "", &folder); !errors.Is(err, store.ErrNotFound) || len(e.feeds(t)) != 0 {
		t.Fatalf("unknown folder: %v", err)
	}
	ch, cancel := e.bus.Subscribe(e.user.ID)
	defer cancel()
	f, err := e.Subscribe(ctx, e.user.ID, "https://a.example/", "", nil)
	if err != nil || f.Unread != 1 || f.Title != "T" || f.LastFetchAt == nil || !f.NextFetchAt.After(time.Now().Add(10*time.Minute)) {
		t.Fatalf("subscribed: %+v, %v", f, err)
	}
	if got := (<-ch).Data.(events.FeedUpdate); got != (events.FeedUpdate{FeedID: f.ID, NewArticles: 1}) {
		t.Errorf("event %+v", got)
	}
	if _, err := e.Subscribe(ctx, e.user.ID, "https://a.example/", "", nil); !errors.Is(err, store.ErrConflict) {
		t.Errorf("twice: %v", err)
	}
}

func TestInterval(t *testing.T) {
	t.Parallel()
	for perDay, want := range map[float64]time.Duration{0: maxInterval, 0.1: maxInterval, 4: 3 * time.Hour, 1000: minInterval} {
		if got := interval(perDay); got < want || got > want+want/10+1 {
			t.Errorf("%v posts a day: %v, want %v", perDay, got, want)
		}
	}
	if got := backoff(1000, errors.New("x")); got < maxBackoff || got > maxBackoff+maxBackoff/10+1 {
		t.Errorf("backoff overflowed: %v", got)
	}
}

func TestIconsAreFetchedOnceForEachWorkingFeed(t *testing.T) {
	bubble(t, 4, func(t *testing.T, e *env, start func() func()) {
		var urls []string
		for i := range 10 { // more than one batch
			urls = append(urls, fmt.Sprintf("https://s%d.example/feed", i))
		}
		e.add(t, e.user.ID, append(urls, "https://plain.example/feed")...)
		stop := start()
		time.Sleep(time.Hour)
		stop()
		with := 0
		for _, f := range e.feeds(t) {
			if f.Icon != "" {
				with++
			}
		}
		if with != 10 || len(e.fetch.icons) != 11 {
			t.Errorf("%d feeds have an icon after %d lookups: %v", with, len(e.fetch.icons), e.fetch.icons)
		}
	})
}

// busySite lists its newest posts and publishes a new one at a steady pace.
type busySite struct {
	fakeFetcher
	start time.Time
	every time.Duration
	lists int
}

func (b *busySite) newest() int { return int(time.Since(b.start) / b.every) }

func (b *busySite) Fetch(context.Context, feed.Request) (*feed.Result, error) {
	p := &feed.Parsed{Title: "Busy"}
	for i := b.newest(); i > b.newest()-b.lists; i-- {
		p.Items = append(p.Items, feed.Item{GUID: fmt.Sprint(i), Title: "t", Published: b.start.Add(time.Duration(i) * b.every)})
	}
	return &feed.Result{Feed: p}, nil
}

func TestBusyFeedLosesNoArticles(t *testing.T) {
	for _, c := range []struct{ perDay, lists int }{{50, 10}, {150, 30}, {90, 25}} {
		t.Run(fmt.Sprint(c), func(t *testing.T) {
			bubble(t, 2, func(t *testing.T, e *env, start func() func()) {
				site := &busySite{start: time.Now(), every: 24 * time.Hour / time.Duration(c.perDay), lists: c.lists}
				e.Scheduler.fetcher = site
				time.Sleep(48 * time.Hour)
				stop := start()
				first := site.newest() - c.lists + 1
				if _, err := e.Subscribe(ctx, e.user.ID, "https://busy.example/feed", "", nil); err != nil {
					t.Fatal(err)
				}
				time.Sleep(2 * 24 * time.Hour)
				stop()
				changes, err := e.st.Changes(ctx, e.user.ID, "", 10_000)
				if err != nil {
					t.Fatal(err)
				}
				// Posts of the last 17 minutes may still be waiting for the next check.
				if want := int((time.Since(site.start)-17*time.Minute)/site.every) - first + 1; len(changes.Articles) < want {
					t.Errorf("%+v: %d of %d articles", c, len(changes.Articles), want)
				}
			})
		})
	}
}

func TestPostsPerDay(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for _, c := range []struct {
		n    int
		ago  time.Duration
		want float64
	}{{0, 0, 0}, {1, time.Hour, 0}, {10, 12 * time.Hour, 20}, {30, 30 * 24 * time.Hour, 1}, {5, time.Minute, 120}} {
		if got := postsPerDay(c.n, now.Add(-c.ago), now); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	// Old, undated and future posts say nothing about the pace.
	items := []feed.Item{{Published: now.AddDate(-5, 0, 0)}, {}, {Published: now.AddDate(0, 0, 3)}, {Published: now.Add(-24 * time.Hour)}, {Published: now.Add(-time.Hour)}}
	if got := fetchedRate(&feed.Parsed{Items: items}, now); got != 2 {
		t.Errorf("mixed dates: %v", got)
	}
}

func TestDeadSiteDoesNotHoldUpOthers(t *testing.T) {
	bubble(t, 8, func(t *testing.T, e *env, start func() func()) {
		var urls []string
		for i := range 300 {
			urls = append(urls, fmt.Sprintf("https://dead.example/%d", i))
		}
		e.fetch.takes = 20 * time.Second
		e.add(t, e.user.ID, append(urls, "https://good.example/feed")...)
		stop := start()
		time.Sleep(time.Minute)
		stop()
		if e.fetch.count("https://good.example/feed") == 0 {
			t.Error("the healthy feed was still waiting after a minute")
		}
	})
}
