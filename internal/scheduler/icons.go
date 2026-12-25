package scheduler

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/events"
	"github.com/Kavinraja-G/DailyRill/internal/store"
)

const (
	iconBatch   = 4
	iconsEvery  = 10 * time.Minute
	iconTimeout = 45 * time.Second
)

// runIcons looks up the icons of new feeds, and now and then those of old ones.
// It runs beside the fetches, so that slow icons never delay articles.
func (s *Scheduler) runIcons(ctx context.Context) {
	tick := time.NewTicker(iconsEvery)
	defer tick.Stop()
	for {
		feeds, err := s.store.FeedsNeedingIcon(ctx, time.Now(), iconBatch)
		if err != nil && ctx.Err() == nil {
			s.log.Error("could not look up feeds without an icon", "error", err)
		}
		if err == nil && len(feeds) > 0 {
			var wg sync.WaitGroup
			errs := make([]error, len(feeds))
			for i, f := range feeds {
				wg.Go(func() { errs[i] = s.fetchIcon(ctx, f) })
			}
			wg.Wait()
			if errors.Join(errs...) == nil {
				continue // there may be more
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.iconWake:
		}
	}
}

// fetchIcon fails only if the result could not be saved.
func (s *Scheduler) fetchIcon(ctx context.Context, f store.Feed) error {
	site := f.SiteURL
	if site == "" {
		site = originOf(f.URL)
	}
	fetchCtx, cancel := context.WithTimeout(ctx, iconTimeout)
	icon, _ := s.fetcher.Icon(fetchCtx, site) // a site without an icon is nothing to report
	cancel()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	err := s.store.SaveIcon(ctx, f.ID, icon, time.Now())
	if errors.Is(err, store.ErrNotFound) {
		return nil // unfollowed meanwhile
	}
	if err != nil {
		s.log.Error("could not save an icon", "feed", f.ID, "error", err)
		return err
	}
	if icon != nil {
		s.bus.Publish(events.Event{Name: events.FeedUpdated, UserID: f.UserID, Data: events.FeedUpdate{FeedID: f.ID}})
	}
	return nil
}
