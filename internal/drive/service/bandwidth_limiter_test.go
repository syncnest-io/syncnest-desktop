package service

import (
	"context"
	"testing"
	"time"
)

func TestBandwidthLimiterSharesLimitAcrossReservations(t *testing.T) {
	limiter := &bandwidthLimiter{}
	limiter.setLimit(1_000)
	now := time.Unix(100, 0)

	if delay, _ := limiter.reserve(100, now); delay != 0 {
		t.Fatalf("first reservation delay = %s, want 0", delay)
	}
	if delay, _ := limiter.reserve(200, now); delay != 100*time.Millisecond {
		t.Fatalf("second reservation delay = %s, want 100ms", delay)
	}
	if delay, _ := limiter.reserve(100, now); delay != 300*time.Millisecond {
		t.Fatalf("third reservation delay = %s, want 300ms", delay)
	}
}

func TestBandwidthLimiterCanBeDisabled(t *testing.T) {
	limiter := &bandwidthLimiter{}
	limiter.setLimit(1)
	limiter.setLimit(0)
	if delay, _ := limiter.reserve(1_000, time.Now()); delay != 0 {
		t.Fatalf("disabled limiter delay = %s, want 0", delay)
	}
}

func TestBandwidthLimiterWakesWaitersWhenLimitChanges(t *testing.T) {
	limiter := &bandwidthLimiter{}
	limiter.setLimit(1)
	if delay, _ := limiter.reserve(1, time.Now()); delay != 0 {
		t.Fatalf("initial reservation delay = %s, want 0", delay)
	}

	done := make(chan error, 1)
	go func() {
		done <- limiter.wait(context.Background(), 1)
	}()
	time.Sleep(20 * time.Millisecond)
	limiter.setLimit(0)

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("wait after disabling limiter: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("waiter did not wake after disabling limiter")
	}
}
