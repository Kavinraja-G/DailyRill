// Package events tells other parts of the server what happened. Live updates in
// the browser listen today; webhooks and plugins are meant to join later.
package events

import "sync"

type Event struct {
	Name   string `json:"-"`
	UserID int64  `json:"-"`
	Data   any
}

// FeedUpdated is sent after every fetch, including failed ones.
const FeedUpdated = "feed.updated"

type FeedUpdate struct {
	FeedID      int64 `json:"feed_id"`
	NewArticles int   `json:"new_articles"`
}

type Bus struct {
	mu   sync.Mutex
	subs map[chan Event]int64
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

func (b *Bus) Publish(e Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch, userID := range b.subs {
		if userID == e.UserID {
			select {
			case ch <- e:
			default:
			}
		}
	}
}
