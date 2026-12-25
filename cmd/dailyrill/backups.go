package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/store"
)

// scheduledBackups makes a backup whenever the newest one is older than every,
// also after downtime. It looks at least once an hour instead of sleeping until
// the next one, because a computer may be suspended and people make backups too.
func scheduledBackups(ctx context.Context, st *store.Store, log *slog.Logger, every time.Duration) {
	for wait := time.Minute; ; { // start-up comes first
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = time.Hour
		if has, err := st.HasUsers(ctx); err != nil || !has {
			continue // nothing to back up yet
		}
		list, _, err := st.Backups()
		if err != nil {
			log.Error("could not list backups", "error", err)
			continue
		}
		if len(list) > 0 {
			// A date in the future means that the clock was wrong once.
			if age := time.Since(list[0].CreatedAt); age >= 0 && age < every {
				wait = min(wait, every-age)
				continue
			}
		}
		if _, err := st.Backup(ctx); err != nil && ctx.Err() == nil {
			log.Error("BACKUP FAILED; trying again in an hour", "error", err)
		}
	}
}
