package adkagents

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestBackoffWithJitter(t *testing.T) {
	// 退避应随 attempt 单调增长（考虑抖动，用下界比较），且不超过上限 8s+抖动
	prevLower := time.Duration(0)
	for attempt := 0; attempt < 6; attempt++ {
		d := backoffWithJitter(attempt)
		base := 500 * time.Millisecond << attempt
		if base > 8*time.Second {
			base = 8 * time.Second
		}
		// d 应落在 [base, base*1.5] 区间
		if d < base {
			t.Errorf("attempt %d: backoff %v below base %v", attempt, d, base)
		}
		if d > base+base/2 {
			t.Errorf("attempt %d: backoff %v exceeds base+jitter %v", attempt, d, base+base/2)
		}
		// 上限校验
		if d > 8*time.Second+4*time.Second {
			t.Errorf("attempt %d: backoff %v exceeds cap", attempt, d)
		}
		_ = prevLower
	}
}

func TestIsRetryableError(t *testing.T) {
	p := &ProxyChatModel{rateLimiter: NewRateLimiter(nil)}

	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"context canceled", context.Canceled, false},
		{"deadline exceeded", context.DeadlineExceeded, false},
		{"connection reset", errors.New("read: connection reset by peer"), true},
		{"timeout", errors.New("request timeout"), true},
		{"rate limit 429", errors.New("HTTP 429 too many requests"), true},
		{"502 bad gateway", errors.New("502 bad gateway"), true},
		{"503", errors.New("upstream returned 503"), true},
		{"plain 400", errors.New("400 bad request: invalid params"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := p.isRetryableError(c.err); got != c.want {
				t.Errorf("isRetryableError(%v) = %v, want %v", c.err, got, c.want)
			}
		})
	}
}

// TestExecuteWithRetry_ContextCanceled 已取消的上下文应立刻返回，不再空转重试
func TestExecuteWithRetry_ContextCanceled(t *testing.T) {
	p := &ProxyChatModel{rateLimiter: NewRateLimiter(nil)}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 立即取消

	_, err := p.executeWithRetry(ctx, nil, nil, func(m *ModelWithMetadata) (any, error) {
		return nil, fmt.Errorf("should not be called")
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got %v", err)
	}
}
