package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/veryharfan/disbursement/internal/config"
	"github.com/veryharfan/disbursement/internal/repository"
)

// Janitor reclaims rows whose lifetime has passed. Both tables it sweeps grow
// on every request that touches them and are never cleaned up by the request
// path itself, so without this they would grow without bound.
type Janitor struct {
	idempotency *repository.IdempotencyRepository
	tokens      *repository.RefreshTokenRepository
	interval    time.Duration
	timeout     time.Duration
	stop        chan struct{}
	done        chan struct{}
}

func NewJanitor(
	idempotency *repository.IdempotencyRepository,
	tokens *repository.RefreshTokenRepository,
	cfg config.Cleanup,
) *Janitor {
	return &Janitor{
		idempotency: idempotency,
		tokens:      tokens,
		interval:    cfg.Interval,
		timeout:     cfg.Timeout,
		stop:        make(chan struct{}),
		done:        make(chan struct{}),
	}
}

func (j *Janitor) Start() {
	go j.run()
}

func (j *Janitor) Shutdown(ctx context.Context) error {
	close(j.stop)
	select {
	case <-j.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// run sweeps once at startup so a service that restarts more often than the
// interval still reclaims anything left behind.
func (j *Janitor) run() {
	defer close(j.done)

	j.sweep()

	ticker := time.NewTicker(j.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			j.sweep()
		case <-j.stop:
			return
		}
	}
}

func (j *Janitor) sweep() {
	ctx, cancel := context.WithTimeout(context.Background(), j.timeout)
	defer cancel()

	keys, err := j.idempotency.DeleteExpired(ctx)
	if err != nil {
		return
	}

	tokens, err := j.tokens.DeleteExpired(ctx)
	if err != nil {
		return
	}

	if keys == 0 && tokens == 0 {
		slog.DebugContext(ctx, "cleanup found nothing to reclaim")
		return
	}
	slog.InfoContext(ctx, "expired rows reclaimed",
		"idempotency_keys", keys, "refresh_tokens", tokens)
}
