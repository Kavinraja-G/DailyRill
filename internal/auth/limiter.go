package auth

import (
	"container/list"
	"sync"
	"time"
)

const (
	freeFailures = 5
	baseLockout  = 30 * time.Second
	maxLockout   = 15 * time.Minute
	forgetAfter  = time.Hour
	maxKeys      = 10_000
)

// Limiter throttles repeated login failures per key.
type Limiter struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	order   *list.List // most recent failure at the front
	now     func() time.Time
}

type attempts struct {
	key         string
	failures    int
	last, until time.Time
}

func NewLimiter() *Limiter {
	return &Limiter{entries: map[string]*list.Element{}, order: list.New(), now: time.Now}
}

// Check reports whether key may try now, and if not, how long to wait.
func (l *Limiter) Check(key string) (retryAfter time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	el, found := l.entries[key]
	if !found {
		return 0, true
	}
	if wait := el.Value.(*attempts).until.Sub(l.now()); wait > 0 {
		return wait, false
	}
	return 0, true
}

func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for back := l.order.Back(); back != nil && now.Sub(back.Value.(*attempts).last) >= forgetAfter; back = l.order.Back() {
		l.remove(back)
	}
	el, found := l.entries[key]
	if found {
		l.order.MoveToFront(el)
	} else {
		if l.order.Len() >= maxKeys {
			l.remove(l.order.Back())
		}
		el = l.order.PushFront(&attempts{key: key})
		l.entries[key] = el
	}
	a := el.Value.(*attempts)
	a.failures++
	a.last = now
	if a.failures >= freeFailures {
		lockout := baseLockout
		for i := freeFailures; i < a.failures && lockout < maxLockout; i++ {
			lockout *= 2
		}
		a.until = now.Add(min(lockout, maxLockout))
	}
}

func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if el, found := l.entries[key]; found {
		l.remove(el)
	}
}

func (l *Limiter) remove(el *list.Element) {
	delete(l.entries, el.Value.(*attempts).key)
	l.order.Remove(el)
}
