package p115

import (
	"context"
	"errors"
	"math/rand"
	"sync"
	"time"
)

const (
	defaultThrottleBaseMs    = 1000
	defaultThrottleMaxMs     = 15000
	defaultMaxRetryAttempts  = 2
	defaultMaxInlineWaitMs   = 3000
	throttleJitterFraction   = 0.25
	defaultGlobalThrottleKey = "*"
)

// AdaptiveThrottle implements in-process exponential backoff with ±25% jitter
// across a global bucket ("*") and per-operation buckets.
// State lives only for the duration of a single CLI process; cross-process
// backoff is signalled via RateLimitError.RetryAfterMs and exit code 5.
type AdaptiveThrottle struct {
	mu      sync.Mutex
	base    time.Duration
	max     time.Duration
	strikes map[string]int
	until   map[string]time.Time
	now     func() time.Time
	randFn  func() float64 // returns [0, 1)
}

// NewAdaptiveThrottle creates an AdaptiveThrottle with default settings.
func NewAdaptiveThrottle() *AdaptiveThrottle {
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	return &AdaptiveThrottle{
		base:    defaultThrottleBaseMs * time.Millisecond,
		max:     defaultThrottleMaxMs * time.Millisecond,
		strikes: make(map[string]int),
		until:   make(map[string]time.Time),
		now:     time.Now,
		randFn:  rng.Float64,
	}
}

func (t *AdaptiveThrottle) keyOrGlobal(key string) string {
	if key == "" {
		return defaultGlobalThrottleKey
	}
	return key
}

// RemainingCooldown returns the longest active cooldown across the global and
// operation-specific buckets.
func (t *AdaptiveThrottle) RemainingCooldown(key string) time.Duration {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	var maxRem time.Duration
	for _, k := range []string{defaultGlobalThrottleKey, t.keyOrGlobal(key)} {
		if u, ok := t.until[k]; ok && u.After(now) {
			if rem := u.Sub(now); rem > maxRem {
				maxRem = rem
			}
		}
	}
	return maxRem
}

// NoteRateLimited increments the strike count for key and global bucket and
// returns the jittered cooldown duration.
func (t *AdaptiveThrottle) NoteRateLimited(key string) time.Duration {
	if t == nil {
		return defaultThrottleBaseMs * time.Millisecond
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	k := t.keyOrGlobal(key)
	t.strikes[k]++
	strike := t.strikes[k]
	if k != defaultGlobalThrottleKey {
		t.strikes[defaultGlobalThrottleKey]++
	}

	delay := t.base
	for i := 1; i < strike; i++ {
		delay *= 2
		if delay >= t.max {
			delay = t.max
			break
		}
	}
	if delay > t.max {
		delay = t.max
	}

	// Apply ±25% jitter.
	jitterMultiplier := 1.0 + (t.randFn()*2.0-1.0)*throttleJitterFraction
	jittered := time.Duration(float64(delay) * jitterMultiplier)
	if jittered < 0 {
		jittered = 0
	}
	if jittered > t.max {
		jittered = t.max
	}

	deadline := t.now().Add(jittered)
	t.until[k] = deadline
	if deadline.After(t.until[defaultGlobalThrottleKey]) {
		t.until[defaultGlobalThrottleKey] = deadline
	}
	return jittered
}

// NoteSuccess resets or decays strike counters after a successful request.
func (t *AdaptiveThrottle) NoteSuccess(key string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	k := t.keyOrGlobal(key)
	if t.strikes[k] > 0 {
		t.strikes[k] = 0
	}
	if t.strikes[defaultGlobalThrottleKey] > 0 {
		t.strikes[defaultGlobalThrottleKey]--
	}
}

// DoWithRetry executes fn under a short in-process backoff budget.
// It performs at most maxAttempts attempts and never sleeps longer than
// maxInlineWait; if the required cooldown exceeds the budget or attempts are
// exhausted, it returns a *RateLimitError carrying RetryAfterMs.
func (t *AdaptiveThrottle) DoWithRetry(
	ctx context.Context,
	key string,
	maxAttempts int,
	maxInlineWait time.Duration,
	sleepFn func(context.Context, time.Duration) error,
	fn func() error,
) error {
	return t.DoWithRetryPolicy(ctx, key, maxAttempts, maxInlineWait, true, sleepFn, fn)
}

// DoWithRetryPolicy behaves like DoWithRetry but allows callers to disable
// automatic retries on WAF_TIMEOUT errors (where server-side state may be
// ambiguous for non-idempotent mutations).
func (t *AdaptiveThrottle) DoWithRetryPolicy(
	ctx context.Context,
	key string,
	maxAttempts int,
	maxInlineWait time.Duration,
	retryWAFTimeout bool,
	sleepFn func(context.Context, time.Duration) error,
	fn func() error,
) error {
	if maxAttempts <= 0 {
		maxAttempts = defaultMaxRetryAttempts
	}
	if maxInlineWait <= 0 {
		maxInlineWait = defaultMaxInlineWaitMs * time.Millisecond
	}
	if sleepFn == nil {
		sleepFn = sleepContext
	}

	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if rem := t.RemainingCooldown(key); rem > 0 {
			if rem > maxInlineWait {
				return &RateLimitError{
					Err:          lastErr,
					RetryAfterMs: rem.Milliseconds(),
				}
			}
			if err := sleepFn(ctx, rem); err != nil {
				return err
			}
		}

		err := fn()
		if err == nil {
			t.NoteSuccess(key)
			return nil
		}
		norm := NormalizeError(err)
		var rlErr *RateLimitError
		if !errors.As(norm, &rlErr) {
			return norm
		}
		wait := t.NoteRateLimited(key)
		rlErr.RetryAfterMs = wait.Milliseconds()
		lastErr = rlErr

		if (rlErr.IsWAF && !retryWAFTimeout) || attempt == maxAttempts-1 || wait > maxInlineWait {
			return rlErr
		}
	}
	return lastErr
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

var defaultThrottle = NewAdaptiveThrottle()
