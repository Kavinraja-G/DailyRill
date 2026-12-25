// Package events tells other parts of the server what happened. Live updates in
// the browser listen today; webhooks and plugins are meant to join later.
package events

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"
)

type Event struct {
	Name   string `json:"name"`
	UserID int64  `json:"user_id"`
	Data   any    `json:"data"`
}

const (
	// FeedUpdated is sent when a fetch brought something new, or when a feed
	// starts or stops failing.
	FeedUpdated = "feed.updated"
	// FeedsDue is sent when feeds were added or should be refreshed now.
	FeedsDue = "feeds.due"
)

type FeedUpdate struct {
	FeedID      int64 `json:"feed_id"`
	NewArticles int   `json:"new_articles"`
}

const (
	// System is the user id for messages between parts of the server.
	System = -1
	// Everyone reaches all subscribers, whoever they are.
	Everyone = 0
)

type Bus struct {
	mu    sync.Mutex
	subs  map[chan Event]int64
	relay Relay
}

func NewBus() *Bus { return &Bus{subs: map[chan Event]int64{}} }

// Subscribe returns one user's events until cancel is called. A subscriber that
// falls behind misses events rather than slowing down the publisher.
func (b *Bus) Subscribe(userID int64) (events <-chan Event, cancel func()) {
	ch := make(chan Event, 64)
	b.mu.Lock()
	b.subs[ch] = userID
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}

// Publish reaches the subscribers of all copies of the server.
func (b *Bus) Publish(e Event) {
	b.mu.Lock()
	relay := b.relay
	b.mu.Unlock()
	if relay != nil {
		if message, err := json.Marshal(e); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if relay.Notify(ctx, string(message)) == nil {
				return // it comes back to this copy too
			}
		}
	}
	b.deliver(e)
}

func (b *Bus) deliver(e Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch, userID := range b.subs {
		if userID == e.UserID || e.UserID == Everyone {
			select {
			case ch <- e:
			default:
			}
		}
	}
}

// Relay carries messages between copies of the server.
type Relay interface {
	Notify(ctx context.Context, message string) error
	// Listen returns when the connection is lost or ctx ends.
	Listen(ctx context.Context, connected func(), receive func(message string)) error
}

// Connect joins this bus with those of the other copies until ctx ends.
func (b *Bus) Connect(ctx context.Context, relay Relay, log *slog.Logger) {
	b.mu.Lock()
	b.relay = relay
	b.mu.Unlock()
	for {
		err := relay.Listen(ctx, func() {
			// Something may have been missed: let everyone look.
			b.deliver(Event{Name: FeedUpdated, UserID: Everyone, Data: struct{}{}})
		}, func(message string) {
			var e struct {
				Event
				Data json.RawMessage `json:"data"`
			}
			if json.Unmarshal([]byte(message), &e) == nil {
				e.Event.Data = e.Data
				b.deliver(e.Event)
			}
		})
		if ctx.Err() != nil {
			return
		}
		log.Warn("lost the connection for live updates; trying again", "error", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
