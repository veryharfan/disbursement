package middleware

import (
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"golang.org/x/time/rate"

	"github.com/veryharfan/disbursement/internal/apperr"
	"github.com/veryharfan/disbursement/internal/reqctx"
	"github.com/veryharfan/disbursement/internal/response"
)

// UserRateLimiter holds one token bucket per user. Buckets for users that have
// gone quiet are swept lazily, so the map cannot grow without bound and there is
// no background goroutine to shut down.
type UserRateLimiter struct {
	mu        sync.Mutex
	buckets   map[uuid.UUID]*userBucket
	limit     rate.Limit
	burst     int
	idleTTL   time.Duration
	lastSweep time.Time
}

type userBucket struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

func NewUserRateLimiter(perMinute int, idleTTL time.Duration) *UserRateLimiter {
	return &UserRateLimiter{
		buckets:   make(map[uuid.UUID]*userBucket),
		limit:     rate.Every(time.Minute / time.Duration(perMinute)),
		burst:     perMinute,
		idleTTL:   idleTTL,
		lastSweep: time.Now(),
	}
}

func (l *UserRateLimiter) reserve(userID uuid.UUID) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	if now.Sub(l.lastSweep) > l.idleTTL {
		l.sweep(now)
		l.lastSweep = now
	}

	bucket, ok := l.buckets[userID]
	if !ok {
		bucket = &userBucket{limiter: rate.NewLimiter(l.limit, l.burst)}
		l.buckets[userID] = bucket
	}
	bucket.lastSeen = now

	reservation := bucket.limiter.Reserve()
	if !reservation.OK() {
		return l.idleTTL, false
	}
	if delay := reservation.Delay(); delay > 0 {
		reservation.Cancel()
		return delay, false
	}
	return 0, true
}

func (l *UserRateLimiter) sweep(now time.Time) {
	for userID, bucket := range l.buckets {
		if now.Sub(bucket.lastSeen) > l.idleTTL {
			delete(l.buckets, userID)
		}
	}
}

// RateLimitRules maps "METHOD /route" to a stricter limiter. Anything not listed
// falls back to standard.
type RateLimitRules struct {
	Standard  *UserRateLimiter
	Overrides map[string]*UserRateLimiter
}

func RateLimit(rules RateLimitRules) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := reqctx.User(c.Request.Context())
		if !ok {
			c.Next()
			return
		}

		limiter := rules.Standard
		if override, found := rules.Overrides[c.Request.Method+" "+c.FullPath()]; found {
			limiter = override
		}

		retryAfter, allowed := limiter.reserve(user.ID)
		if !allowed {
			slog.WarnContext(c.Request.Context(), "rate limit exceeded",
				"user_id", user.ID, "method", c.Request.Method, "route", c.FullPath())

			c.Header("Retry-After", strconv.Itoa(int(retryAfter.Seconds())+1))
			response.Fail(c, apperr.RateLimited())
			return
		}

		c.Next()
	}
}
