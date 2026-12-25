package scheduler

import (
	"context"
	"time"
)

const cleanEvery = time.Hour

// runCleanup removes old read articles for the users who chose that.
func (s *Scheduler) runCleanup(ctx context.Context) {
	for {
		n, err := s.store.RemoveOldArticles(ctx, time.Now())
		if err != nil && ctx.Err() == nil {
			s.log.Error("could not remove old articles", "error", err)
		} else if n > 0 {
			s.log.Info("removed old read articles", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(cleanEvery):
		}
	}
}
