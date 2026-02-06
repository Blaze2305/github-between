package store

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisStore implements the Store interface using Redis.
type RedisStore struct {
	client *redis.Client
	prefix string
}

// RedisConfig holds Redis connection configuration.
type RedisConfig struct {
	Addr     string
	Password string
	DB       int
	Prefix   string
}

// NewRedisStore creates a new Redis-backed store.
func NewRedisStore(cfg RedisConfig) (*RedisStore, error) {
	client := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})

	// Test connection
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("failed to connect to redis: %w", err)
	}

	prefix := cfg.Prefix
	if prefix == "" {
		prefix = "ghproxy"
	}

	return &RedisStore{
		client: client,
		prefix: prefix,
	}, nil
}

// keyApps returns the key for the sorted set of apps.
func (r *RedisStore) keyApps() string {
	return r.prefix + ":apps"
}

// keyRateLimit returns the key for an app's rate limit hash.
func (r *RedisStore) keyRateLimit(clientID string) string {
	return r.prefix + ":ratelimit:" + clientID
}

// RegisterApp adds an app to the store.
func (r *RedisStore) RegisterApp(ctx context.Context, clientID string) error {
	// Add to sorted set with score 0 (NX = only if not exists)
	return r.client.ZAddNX(ctx, r.keyApps(), redis.Z{
		Score:  0,
		Member: clientID,
	}).Err()
}

// GetAppStats returns usage statistics for an app.
func (r *RedisStore) GetAppStats(ctx context.Context, clientID string) (*AppStats, error) {
	// Check if app exists in sorted set
	_, err := r.client.ZScore(ctx, r.keyApps(), clientID).Result()
	if err == redis.Nil {
		return nil, ErrAppNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to check app: %w", err)
	}

	// Get rate limit info
	rl, err := r.getRateLimit(ctx, clientID)
	if err != nil {
		return nil, err
	}

	return &AppStats{
		ClientID:  clientID,
		RateLimit: rl,
	}, nil
}

// IncrementUsage atomically increments the usage count.
func (r *RedisStore) IncrementUsage(ctx context.Context, clientID string) (int64, error) {
	newScore, err := r.client.ZIncrBy(ctx, r.keyApps(), 1, clientID).Result()
	if err != nil {
		return 0, fmt.Errorf("failed to increment usage: %w", err)
	}
	return int64(newScore), nil
}

// UpdateRateLimit updates rate limit info for an app.
func (r *RedisStore) UpdateRateLimit(ctx context.Context, clientID string, info RateLimitInfo) error {
	key := r.keyRateLimit(clientID)

	// Use pipeline to update both the hash and sorted set score atomically
	pipe := r.client.Pipeline()

	// Update rate limit hash
	pipe.HSet(ctx, key,
		"limit", info.Limit,
		"remaining", info.Remaining,
		"used", info.Used,
		"reset_at", info.ResetAt.Unix(),
	)

	// Update sorted set score to rate_limit.used for selection
	pipe.ZAdd(ctx, r.keyApps(), redis.Z{
		Score:  float64(info.Used),
		Member: clientID,
	})

	_, err := pipe.Exec(ctx)
	return err
}

// GetLeastUsedApp returns the client ID with the lowest rate limit Used value.
func (r *RedisStore) GetLeastUsedApp(ctx context.Context) (string, error) {
	// Get the first element from sorted set (lowest score = lowest rate_limit.used)
	result, err := r.client.ZRange(ctx, r.keyApps(), 0, 0).Result()
	if err != nil {
		return "", fmt.Errorf("failed to get least used app: %w", err)
	}
	if len(result) == 0 {
		return "", ErrNoApps
	}
	return result[0], nil
}

// GetAllStats returns stats for all apps.
func (r *RedisStore) GetAllStats(ctx context.Context) ([]AppStats, error) {
	// Get all members with scores
	results, err := r.client.ZRangeWithScores(ctx, r.keyApps(), 0, -1).Result()
	if err != nil {
		return nil, fmt.Errorf("failed to get all stats: %w", err)
	}

	stats := make([]AppStats, 0, len(results))
	for _, z := range results {
		clientID := z.Member.(string)
		rl, err := r.getRateLimit(ctx, clientID)
		if err != nil {
			// Log error but continue
			rl = RateLimitInfo{}
		}

		stats = append(stats, AppStats{
			ClientID:  clientID,
			RateLimit: rl,
		})
	}

	return stats, nil
}

// Close closes the Redis connection.
func (r *RedisStore) Close() error {
	return r.client.Close()
}

// getRateLimit retrieves rate limit info from Redis.
func (r *RedisStore) getRateLimit(ctx context.Context, clientID string) (RateLimitInfo, error) {
	key := r.keyRateLimit(clientID)
	result, err := r.client.HGetAll(ctx, key).Result()
	if err != nil {
		return RateLimitInfo{}, fmt.Errorf("failed to get rate limit: %w", err)
	}

	if len(result) == 0 {
		return RateLimitInfo{}, nil
	}

	limit, _ := strconv.Atoi(result["limit"])
	remaining, _ := strconv.Atoi(result["remaining"])
	used, _ := strconv.Atoi(result["used"])
	resetAt, _ := strconv.ParseInt(result["reset_at"], 10, 64)

	return RateLimitInfo{
		Limit:     limit,
		Remaining: remaining,
		Used:      used,
		ResetAt:   time.Unix(resetAt, 0),
	}, nil
}
