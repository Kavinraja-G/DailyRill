// Package scheduler decides when each feed is fetched and saves the results.
package scheduler

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/url"
	"sync"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/events"
	"github.com/Kavinraja-G/DailyRill/internal/feed"
	"github.com/Kavinraja-G/DailyRill/internal/store"
)

const (
	pollEvery   = 15 * time.Second
	perHost     = 2
	minInterval = 15 * time.Minute
	maxInterval = 6 * time.Hour
	maxBackoff  = 24 * time.Hour
	savePause   = time.Minute
	rateWindow  = 30 * 24 * time.Hour
)

type Fetcher interface {
	Fetch(context.Context, feed.Request) (*feed.Result, error)
	Icon(ctx context.Context, site string) (*feed.Icon, error)
}

// FetchError means the other site is the problem. Its text is safe to show.
type FetchError struct{ Err error }

func (e *FetchError) Error() string { return e.Err.Error() }
func (e *FetchError) Unwrap() error { return e.Err }

type Scheduler struct {
	store   *store.Store
	fetcher Fetcher
	bus     *events.Bus
	log     *slog.Logger
	workers int

	iconWake chan struct{}
}

func New(st *store.Store, f Fetcher, bus *events.Bus, log *slog.Logger, workers int) *Scheduler {
	return &Scheduler{store: st, fetcher: f, bus: bus, log: log, workers: workers, iconWake: make(chan struct{}, 1)}
}

// Wake makes the scheduler look for due feeds now. The one that is running may
// be in another copy of the server.
func (s *Scheduler) Wake() {
	s.bus.Publish(events.Event{Name: events.FeedsDue, UserID: events.System})
}

func (s *Scheduler) wakeIcons() {
	select {
	case s.iconWake <- struct{}{}:
	default:
	}
}

// Run fetches due feeds until ctx ends, then waits for its workers.
func (s *Scheduler) Run(ctx context.Context) {
	var (
		wg      sync.WaitGroup
		done    = make(chan store.Feed)
		tick    = time.NewTicker(pollEvery)
		running = map[int64]bool{}
		hosts   = map[string]int{}
		queue   []store.Feed
		reload  = true
	)
	defer wg.Wait()
	defer tick.Stop()
	wake, cancel := s.bus.Subscribe(events.System)
	defer cancel()
	wg.Go(func() { s.runIcons(ctx) })
	wg.Go(func() { s.runCleanup(ctx) })
	for {
		if reload || len(queue) == 0 {
			due, err := s.store.DueFeeds(ctx, time.Now())
			if err != nil && ctx.Err() == nil {
				s.log.Error("could not look up due feeds", "error", err)
			}
			queue, reload = due, false
		}
		rest := queue[:0]
		for _, f := range queue {
			host := hostOf(f.URL)
			switch {
			case running[f.ID]: // already on it
			case len(running) >= s.workers || hosts[host] >= perHost:
				rest = append(rest, f)
			default:
				running[f.ID] = true
				hosts[host]++
				wg.Go(func() {
					s.fetch(ctx, f)
					select {
					case done <- f:
					case <-ctx.Done():
					}
				})
			}
		}
		queue = rest

		select {
		case <-ctx.Done():
			return
		case f := <-done:
			delete(running, f.ID)
			host := hostOf(f.URL)
			if hosts[host]--; hosts[host] == 0 {
				delete(hosts, host)
			}
		case <-tick.C:
			reload = true
		case <-wake:
			reload = true
			s.wakeIcons()
		}
	}
}

func (s *Scheduler) fetch(ctx context.Context, f store.Feed) {
	res, err := s.fetcher.Fetch(ctx, feed.Request{URL: f.URL, ETag: f.ETag, LastModified: f.LastModified})
	if ctx.Err() != nil {
		return // shutting down, not the feed's fault
	}
	if _, err := s.save(ctx, f, res, err); err != nil && !harmless(err) && ctx.Err() == nil {
		s.log.Error("could not save feed", "feed", f.ID, "error", err)
		// The feed is still due. Without a pause it would be fetched again and again,
		// for as long as the disk is full.
		select {
		case <-ctx.Done():
		case <-time.After(savePause):
		}
	}
}

// harmless errors mean that someone unfollowed the feed meanwhile, or that two
// copies of the server fetched it at the same moment while one took over.
func harmless(err error) bool {
	return errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrConflict)
}

// Subscribe fetches url and, if it is a feed, adds it with its articles.
func (s *Scheduler) Subscribe(ctx context.Context, userID int64, address, title string, folderID *int64) (store.Feed, error) {
	address, err := feed.CleanURL(address)
	if err != nil {
		return store.Feed{}, &FetchError{err}
	}
	res, err := s.fetcher.Fetch(ctx, feed.Request{URL: address})
	if err != nil {
		return store.Feed{}, &FetchError{err}
	}
	if res.MovedTo != "" {
		address = res.MovedTo
	}
	f, err := s.store.CreateFeed(ctx, userID, address, title, folderID)
	if err != nil {
		return f, err
	}
	if _, err := s.save(ctx, f, res, nil); err != nil {
		return f, err
	}
	s.Wake() // for the icon
	return s.store.Feed(ctx, userID, f.ID)
}

func (s *Scheduler) save(ctx context.Context, f store.Feed, res *feed.Result, fetchErr error) (int, error) {
	now := time.Now()
	out := store.FetchOutcome{FeedID: f.ID, Result: res}
	if fetchErr != nil {
		out.Error, out.Result = fetchErr.Error(), nil
		out.NextFetchAt = now.Add(backoff(f.ErrorCount, fetchErr))
	} else {
		n, oldest, err := s.store.PostsSince(ctx, f.ID, now.Add(-rateWindow))
		if err != nil {
			return 0, err
		}
		// What was just fetched is not stored yet. For a new feed it is all there is.
		out.NextFetchAt = now.Add(interval(max(postsPerDay(n, oldest, now), fetchedRate(res.Feed, now))))
	}
	added, err := s.store.SaveFetch(ctx, out)
	if err == nil {
		s.wakeIcons()
		// Every open page loads its lists again after this, so only if they changed.
		if added > 0 || f.LastFetchAt == nil || out.Error != f.LastError {
			s.bus.Publish(events.Event{Name: events.FeedUpdated, UserID: f.UserID, Data: events.FeedUpdate{FeedID: f.ID, NewArticles: added}})
		}
	}
	return added, err
}

func fetchedRate(p *feed.Parsed, now time.Time) float64 {
	if p == nil {
		return 0
	}
	n, oldest := 0, now
	for _, it := range p.Items {
		if it.Published.After(now.Add(-rateWindow)) && !it.Published.After(now) {
			n++
			if it.Published.Before(oldest) {
				oldest = it.Published
			}
		}
	}
	return postsPerDay(n, oldest, now)
}

// postsPerDay estimates a rate from n recent posts. It measures from the oldest
// one, because a busy feed may only reach back a few hours. A single post says
// nothing about how often there is one.
func postsPerDay(n int, oldest, now time.Time) float64 {
	if n < 2 {
		return 0
	}
	return float64(n) / (max(now.Sub(oldest), time.Hour).Hours() / 24)
}

// interval checks a feed about twice per expected post, within fixed limits.
func interval(postsPerDay float64) time.Duration {
	d := maxInterval
	if postsPerDay > 0 {
		d = time.Duration(float64(12*time.Hour) / postsPerDay)
	}
	return jitter(min(max(d, minInterval), maxInterval))
}

func backoff(earlierErrors int, err error) time.Duration {
	d := min(30*time.Minute<<min(earlierErrors, 10), maxBackoff)
	var status *feed.StatusError
	if errors.As(err, &status) {
		d = max(d, min(status.RetryAfter, maxBackoff))
	}
	return jitter(d)
}

// jitter keeps feeds that were added together from being fetched together forever.
func jitter(d time.Duration) time.Duration {
	return d + time.Duration(rand.Int64N(int64(d)/10+1))
}

func originOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return (&url.URL{Scheme: u.Scheme, User: u.User, Host: u.Host}).String()
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Hostname()
}
