package auth

import (
	"strconv"
	"sync"
	"testing"
	"time"
)

func testLimiter() (*Limiter, *time.Time) {
	now := time.Unix(1_000_000, 0)
	l := NewLimiter()
	l.now = func() time.Time { return now }
	return l, &now
}

func TestLimiterLockout(t *testing.T) {
	l, now := testLimiter()
	for range 4 {
		l.Fail("a")
	}
	if _, ok := l.Check("a"); !ok {
		t.Fatal("locked too early")
	}
	for _, want := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute} {
		l.Fail("a")
		if got, ok := l.Check("a"); ok || got != want {
			t.Fatalf("got %v %v, want %v", got, ok, want)
		}
		*now = now.Add(want)
		if _, ok := l.Check("a"); !ok {
			t.Fatal("still locked after waiting")
		}
	}
	if _, ok := l.Check("b"); !ok {
		t.Fatal("other key locked")
	}
}

func TestLimiterResetAndForget(t *testing.T) {
	l, now := testLimiter()
	for range 5 {
		l.Fail("a")
		l.Fail("b")
	}
	l.Reset("a")
	if _, ok := l.Check("a"); !ok {
		t.Fatal("reset did not unlock")
	}
	*now = now.Add(time.Hour)
	l.Fail("b")
	if _, ok := l.Check("b"); !ok {
		t.Fatal("old failures not forgotten")
	}
}

func TestLimiterBounded(t *testing.T) {
	l, now := testLimiter()
	for i := range maxKeys + 10 {
		*now = now.Add(time.Millisecond)
		l.Fail(strconv.Itoa(i))
	}
	if len(l.entries) != maxKeys || l.order.Len() != maxKeys {
		t.Fatalf("size %d/%d", len(l.entries), l.order.Len())
	}
	if _, ok := l.entries["9"]; ok {
		t.Fatal("oldest not evicted")
	}
	if _, ok := l.entries["10"]; !ok {
		t.Fatal("newer key evicted")
	}
	*now = now.Add(2 * time.Hour)
	l.Fail("fresh")
	if len(l.entries) != 1 {
		t.Fatalf("stale entries kept: %d", len(l.entries))
	}
}

func TestLimiterConcurrent(t *testing.T) {
	l := NewLimiter()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for i := range 200 {
				key := strconv.Itoa(i % 5)
				l.Fail(key)
				l.Check(key)
				l.Reset(key)
			}
		})
	}
	wg.Wait()
}
