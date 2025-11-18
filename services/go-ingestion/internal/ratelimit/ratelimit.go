package ratelimit

import (
	"context"
	"fmt"
	"time"

	"github.com/yourusername/edgestream/internal/cache"
)

type RateLimiter interface {
	Allow(ctx context.Context, key string) (bool, error)
	Reset(ctx context.Context, key string) error
}

type RedisRateLimiter struct {
	cache          *cache.RedisCache
	requestsPerWindow int
	windowDuration time.Duration
}

func NewRedisRateLimiter(cache *cache.RedisCache, requestsPerWindow int, windowDuration time.Duration) *RedisRateLimiter {
	return &RedisRateLimiter{
		cache:          cache,
		requestsPerWindow: requestsPerWindow,
		windowDuration: windowDuration,
	}
}

// Allow checks if a request should be allowed based on rate limiting
// Uses token bucket algorithm with Redis
func (r *RedisRateLimiter) Allow(ctx context.Context, key string) (bool, error) {
	rateLimitKey := fmt.Sprintf("ratelimit:%s", key)

	// Increment the counter
	count, err := r.cache.Incr(ctx, rateLimitKey)
	if err != nil {
		return false, fmt.Errorf("failed to increment rate limit counter: %w", err)
	}

	// Set expiration on first request
	if count == 1 {
		if err := r.cache.Expire(ctx, rateLimitKey, r.windowDuration); err != nil {
			return false, fmt.Errorf("failed to set expiration: %w", err)
		}
	}

	// Check if limit exceeded
	if count > int64(r.requestsPerWindow) {
		return false, nil
	}

	return true, nil
}

// Reset resets the rate limit for a given key
func (r *RedisRateLimiter) Reset(ctx context.Context, key string) error {
	rateLimitKey := fmt.Sprintf("ratelimit:%s", key)
	return r.cache.Delete(ctx, rateLimitKey)
}

// GetRemaining returns the number of remaining requests for a key
func (r *RedisRateLimiter) GetRemaining(ctx context.Context, key string) (int, error) {
	rateLimitKey := fmt.Sprintf("ratelimit:%s", key)

	count, err := r.cache.Get(ctx, rateLimitKey)
	if err != nil {
		// If key doesn't exist, all requests are remaining
		return r.requestsPerWindow, nil
	}

	var currentCount int
	fmt.Sscanf(count, "%d", &currentCount)

	remaining := r.requestsPerWindow - currentCount
	if remaining < 0 {
		remaining = 0
	}

	return remaining, nil
}
