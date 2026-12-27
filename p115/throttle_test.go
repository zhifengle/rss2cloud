package p115

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAdaptiveThrottleBackoffAndReset(t *testing.T) {
	th := NewAdaptiveThrottle()
	now := time.Unix(1000, 0)
	th.now = func() time.Time { return now }
	th.randFn = func() float64 { return 0.5 } // neutral jitter (multiplier 1.0)

	d1 := th.NoteRateLimited("op")
	d2 := th.NoteRateLimited("op")
	if d1 != 1000*time.Millisecond {
		t.Fatalf("d1 = %v, want 1s", d1)
	}
	if d2 != 2000*time.Millisecond {
		t.Fatalf("d2 = %v, want 2s", d2)
	}

	th.NoteSuccess("op")
	d3 := th.NoteRateLimited("op")
	if d3 != 1000*time.Millisecond {
		t.Fatalf("after reset d3 = %v, want 1s", d3)
	}
}

func TestAdaptiveThrottleJitterBounds(t *testing.T) {
	th := NewAdaptiveThrottle()
	th.randFn = func() float64 { return 0.0 }
	low := th.NoteRateLimited("low")
	th.randFn = func() float64 { return 1.0 }
	high := th.NoteRateLimited("high")
	if low != 750*time.Millisecond {
		t.Fatalf("low jitter = %v, want 750ms", low)
	}
	if high != 1250*time.Millisecond {
		t.Fatalf("high jitter = %v, want 1250ms", high)
	}
}

func TestAdaptiveThrottleDoWithRetryExhaustsBudget(t *testing.T) {
	th := NewAdaptiveThrottle()
	now := time.Unix(2000, 0)
	th.now = func() time.Time { return now }
	th.randFn = func() float64 { return 0.5 }

	calls := 0
	var sleeps []time.Duration
	err := th.DoWithRetry(context.Background(), "offline.add", 2, 3*time.Second, func(_ context.Context, d time.Duration) error {
		sleeps = append(sleeps, d)
		now = now.Add(d)
		return nil
	}, func() error {
		calls++
		return errors.New("too many requests")
	})

	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
	if len(sleeps) != 1 || sleeps[0] != 1000*time.Millisecond {
		t.Fatalf("unexpected sleeps: %v", sleeps)
	}
	var rl *RateLimitError
	if !errors.As(err, &rl) || rl.RetryAfterMs != 2000 {
		t.Fatalf("expected RateLimitError with retry_after_ms=2000, got %#v", err)
	}
}
