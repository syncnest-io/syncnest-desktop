package service

import (
	"testing"
	"time"
)

func TestBandwidthLimiterSharesLimitAcrossReservations(t *testing.T) {
	limiter := &bandwidthLimiter{}
	limiter.setLimit(1_000)
	now := time.Unix(100, 0)

	if delay := limiter.reserve(100, now); delay != 0 {
		t.Fatalf("first reservation delay = %s, want 0", delay)
	}
	if delay := limiter.reserve(200, now); delay != 100*time.Millisecond {
		t.Fatalf("second reservation delay = %s, want 100ms", delay)
	}
	if delay := limiter.reserve(100, now); delay != 300*time.Millisecond {
		t.Fatalf("third reservation delay = %s, want 300ms", delay)
	}
}

func TestBandwidthLimiterCanBeDisabled(t *testing.T) {
	limiter := &bandwidthLimiter{}
	limiter.setLimit(1)
	limiter.setLimit(0)
	if delay := limiter.reserve(1_000, time.Now()); delay != 0 {
		t.Fatalf("disabled limiter delay = %s, want 0", delay)
	}
}
