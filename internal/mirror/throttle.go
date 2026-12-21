package mirror

import (
	"context"
	"sync"
	"time"
)

// DynamicSemaphore is a concurrency limiter whose capacity can be adjusted
// safely at runtime without dropping in-flight holders.
type DynamicSemaphore struct {
	mu      sync.Mutex
	limit   int
	inUse   int
	waiters []chan struct{}
}

// NewDynamicSemaphore creates a DynamicSemaphore with initial capacity >= 1.
func NewDynamicSemaphore(limit int) *DynamicSemaphore {
	if limit < 1 {
		limit = 1
	}
	return &DynamicSemaphore{limit: limit}
}

// SetLimit updates the maximum concurrent holders and wakes queued waiters if capacity increased.
func (s *DynamicSemaphore) SetLimit(limit int) {
	if limit < 1 {
		limit = 1
	}
	s.mu.Lock()
	s.limit = limit
	s.wakeWaitersLocked()
	s.mu.Unlock()
}

// Limit returns the current concurrency limit.
func (s *DynamicSemaphore) Limit() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.limit
}

// Acquire blocks until a slot is available or ctx is canceled.
func (s *DynamicSemaphore) Acquire(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.mu.Lock()
		if s.inUse < s.limit {
			s.inUse++
			s.mu.Unlock()
			return nil
		}
		ch := make(chan struct{})
		s.waiters = append(s.waiters, ch)
		s.mu.Unlock()

		select {
		case <-ch:
			// Re-check in loop in case another goroutine acquired or limit shrank.
		case <-ctx.Done():
			s.removeWaiter(ch)
			return ctx.Err()
		}
	}
}

// Release returns a slot and wakes the next queued waiter if capacity allows.
func (s *DynamicSemaphore) Release() {
	s.mu.Lock()
	if s.inUse > 0 {
		s.inUse--
	}
	s.wakeWaitersLocked()
	s.mu.Unlock()
}

func (s *DynamicSemaphore) wakeWaitersLocked() {
	for len(s.waiters) > 0 && s.inUse < s.limit {
		ch := s.waiters[0]
		s.waiters = s.waiters[1:]
		close(ch)
	}
}

func (s *DynamicSemaphore) removeWaiter(target chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, ch := range s.waiters {
		if ch == target {
			s.waiters = append(s.waiters[:i], s.waiters[i+1:]...)
			return
		}
	}
}

// BandwidthLimiter enforces an optional global bytes-per-second cap across
// all active download streams using a shared token bucket.
type BandwidthLimiter struct {
	mu           sync.Mutex
	bytesPerSec  float64
	tokens       float64
	burst        float64
	lastRefillAt time.Time
}

// NewBandwidthLimiter constructs a BandwidthLimiter (<= 0 means unlimited).
func NewBandwidthLimiter(bytesPerSec int64) *BandwidthLimiter {
	l := &BandwidthLimiter{lastRefillAt: time.Now()}
	l.SetBytesPerSec(bytesPerSec)
	return l
}

// SetBytesPerSec updates the rate limit dynamically (<= 0 disables throttling).
func (l *BandwidthLimiter) SetBytesPerSec(bytesPerSec int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if bytesPerSec <= 0 {
		l.bytesPerSec = 0
		l.burst = 0
		l.tokens = 0
		return
	}
	l.bytesPerSec = float64(bytesPerSec)
	// Allow up to 250ms of burst (at least 64 KiB) for smooth TCP reads.
	burst := float64(bytesPerSec) * 0.25
	if burst < 64*1024 {
		burst = 64 * 1024
	}
	l.burst = burst
	if l.tokens > burst {
		l.tokens = burst
	}
	l.lastRefillAt = time.Now()
}

// Wait blocks until n bytes are permitted under the configured bandwidth cap,
// or until ctx is canceled.
func (l *BandwidthLimiter) Wait(ctx context.Context, n int) error {
	if n <= 0 {
		return nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		l.mu.Lock()
		rate := l.bytesPerSec
		if rate <= 0 {
			l.mu.Unlock()
			return nil
		}

		now := time.Now()
		elapsed := now.Sub(l.lastRefillAt).Seconds()
		if elapsed > 0 {
			l.tokens += elapsed * rate
			if l.tokens > l.burst {
				l.tokens = l.burst
			}
			l.lastRefillAt = now
		}

		want := float64(n)
		if l.tokens >= want {
			l.tokens -= want
			l.mu.Unlock()
			return nil
		}

		// Consume whatever tokens exist now and sleep for the remaining deficit.
		deficit := want - l.tokens
		l.tokens = 0
		waitDur := time.Duration(deficit / rate * float64(time.Second))
		l.mu.Unlock()

		if waitDur < time.Millisecond {
			waitDur = time.Millisecond
		}
		if waitDur > 250*time.Millisecond {
			// Cap individual sleep slice so live rate changes or cancellation respond quickly.
			waitDur = 250 * time.Millisecond
		}
		timer := time.NewTimer(waitDur)
		select {
		case <-timer.C:
			// Loop to re-check rate & consume any remaining deficit if clamped.
			if deficit > rate*0.25 {
				n = int(deficit - rate*0.25)
				if n <= 0 {
					return nil
				}
				continue
			}
			return nil
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}
