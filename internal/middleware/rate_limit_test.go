package middleware

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestUserRateLimiterAllowsUpToTheBurst(t *testing.T) {
	limiter := NewUserRateLimiter(5, time.Minute)
	user := uuid.New()

	for i := 1; i <= 5; i++ {
		if _, allowed := limiter.reserve(user); !allowed {
			t.Fatalf("request %d should have been allowed", i)
		}
	}

	retryAfter, allowed := limiter.reserve(user)
	if allowed {
		t.Fatal("the 6th request should have been rejected")
	}
	if retryAfter <= 0 {
		t.Errorf("a rejected request must report when to retry, got %v", retryAfter)
	}
}

func TestUserRateLimiterRetryAfterMatchesTheRate(t *testing.T) {
	limiter := NewUserRateLimiter(6, time.Minute)
	user := uuid.New()

	for range 6 {
		limiter.reserve(user)
	}

	retryAfter, _ := limiter.reserve(user)

	// 6 per minute means one token every 10 seconds.
	if retryAfter > 10*time.Second || retryAfter < 9*time.Second {
		t.Errorf("retryAfter = %v, expected roughly 10s for 6/minute", retryAfter)
	}
}

func TestUserRateLimiterIsPerUser(t *testing.T) {
	limiter := NewUserRateLimiter(2, time.Minute)
	first, second := uuid.New(), uuid.New()

	limiter.reserve(first)
	limiter.reserve(first)

	if _, allowed := limiter.reserve(first); allowed {
		t.Fatal("the first user should be exhausted")
	}
	if _, allowed := limiter.reserve(second); !allowed {
		t.Fatal("one user exhausting their bucket must not affect another")
	}
}

func TestUserRateLimiterRejectionDoesNotConsumeTokens(t *testing.T) {
	limiter := NewUserRateLimiter(1, time.Minute)
	user := uuid.New()

	limiter.reserve(user)

	first, _ := limiter.reserve(user)
	second, _ := limiter.reserve(user)

	// A rejected reservation is cancelled, so repeated rejections must not push
	// the retry time further and further out.
	if second > first+time.Second {
		t.Errorf("repeated rejections extended the wait: %v then %v", first, second)
	}
}

func TestUserRateLimiterEvictsIdleUsers(t *testing.T) {
	limiter := NewUserRateLimiter(5, 10*time.Millisecond)
	user := uuid.New()

	limiter.reserve(user)
	if len(limiter.buckets) != 1 {
		t.Fatalf("expected the user to be tracked, got %d buckets", len(limiter.buckets))
	}

	time.Sleep(20 * time.Millisecond)
	limiter.reserve(uuid.New())

	if _, stillTracked := limiter.buckets[user]; stillTracked {
		t.Error("an idle user's bucket should have been swept")
	}
}
