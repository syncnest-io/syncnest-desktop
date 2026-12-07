package service

import (
	"context"
	"sync"
	"time"
)

type bandwidthLimiter struct {
	mu             sync.Mutex
	bytesPerSecond int64
	nextAvailable  time.Time
}

func (l *bandwidthLimiter) setLimit(bytesPerSecond int64) {
	if bytesPerSecond < 0 {
		bytesPerSecond = 0
	}
	l.mu.Lock()
	l.bytesPerSecond = bytesPerSecond
	l.nextAvailable = time.Time{}
	l.mu.Unlock()
}

func (l *bandwidthLimiter) wait(ctx context.Context, bytes int) error {
	delay := l.reserve(int64(bytes), time.Now())
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (l *bandwidthLimiter) reserve(bytes int64, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if bytes <= 0 || l.bytesPerSecond <= 0 {
		return 0
	}
	if l.nextAvailable.Before(now) {
		l.nextAvailable = now
	}
	start := l.nextAvailable
	duration := time.Duration(float64(bytes) / float64(l.bytesPerSecond) * float64(time.Second))
	if duration < time.Nanosecond {
		duration = time.Nanosecond
	}
	l.nextAvailable = l.nextAvailable.Add(duration)
	return start.Sub(now)
}
