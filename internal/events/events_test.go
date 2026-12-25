package events

import "testing"

func TestBus(t *testing.T) {
	t.Parallel()
	b := NewBus()
	mine, cancel := b.Subscribe(1)
	theirs, cancelTheirs := b.Subscribe(2)
	defer cancelTheirs()
	for range 1000 { // a full subscriber must not block the publisher
		b.Publish(Event{Name: FeedUpdated, UserID: 1})
	}
	if len(mine) != cap(mine) || len(theirs) != 0 {
		t.Fatalf("delivered %d and %d", len(mine), len(theirs))
	}
	cancel()
	for len(mine) > 0 {
		<-mine
	}
	b.Publish(Event{UserID: 1})
	if len(mine) != 0 || len(b.subs) != 1 {
		t.Error("cancel did not unsubscribe")
	}
}
