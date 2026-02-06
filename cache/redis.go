package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisCache is a Redis-backed response cache.
type RedisCache struct {
	client *redis.Client
	prefix string
	ttl    time.Duration
}

// RedisConfig holds Redis cache configuration.
type RedisConfig struct {
	Addr     string
	Password string
	DB       int
	Prefix   string
	TTL      time.Duration
}

// redisItem is the JSON-serializable cache item for Redis.
type redisItem struct {
	Body       []byte            `json:"body"`
	Headers    map[string]string `json:"headers"`
	StatusCode int               `json:"status_code"`
	CreatedAt  int64             `json:"created_at"`
	ExpiresAt  int64             `json:"expires_at"`
}

// NewRedisCache creates a new Redis-backed cache.
func NewRedisCache(cfg RedisConfig) (*RedisCache, error) {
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
		prefix = "ghproxy:cache"
	}

	ttl := cfg.TTL
	if ttl <= 0 {
		ttl = 60 * time.Second
	}

	return &RedisCache{
		client: client,
		prefix: prefix,
		ttl:    ttl,
	}, nil
}

// key returns the full Redis key for a cache key.
func (c *RedisCache) key(k string) string {
	return c.prefix + ":" + k
}

// Get retrieves an item from the cache.
func (c *RedisCache) Get(key string) *Item {
	ctx := context.Background()

	data, err := c.client.Get(ctx, c.key(key)).Bytes()
	if err == redis.Nil {
		return nil
	}
	if err != nil {
		return nil
	}

	var ri redisItem
	if err := json.Unmarshal(data, &ri); err != nil {
		return nil
	}

	// Check expiration
	if time.Now().Unix() > ri.ExpiresAt {
		c.client.Del(ctx, c.key(key))
		return nil
	}

	// Convert headers back to http.Header
	headers := make(http.Header)
	for k, v := range ri.Headers {
		headers.Set(k, v)
	}

	return &Item{
		Body:       ri.Body,
		Headers:    headers,
		StatusCode: ri.StatusCode,
		CreatedAt:  time.Unix(ri.CreatedAt, 0),
		ExpiresAt:  time.Unix(ri.ExpiresAt, 0),
	}
}

// Set stores an item in the cache.
func (c *RedisCache) Set(key string, body []byte, headers http.Header, statusCode int) {
	// Only cache successful responses
	if statusCode < 200 || statusCode >= 300 {
		return
	}

	ctx := context.Background()
	now := time.Now()

	// Flatten headers to single values for JSON
	flatHeaders := make(map[string]string)
	for k, v := range headers {
		if len(v) > 0 {
			flatHeaders[k] = v[0]
		}
	}

	ri := redisItem{
		Body:       body,
		Headers:    flatHeaders,
		StatusCode: statusCode,
		CreatedAt:  now.Unix(),
		ExpiresAt:  now.Add(c.ttl).Unix(),
	}

	data, err := json.Marshal(ri)
	if err != nil {
		return
	}

	c.client.Set(ctx, c.key(key), data, c.ttl)
}

// Delete removes an item from the cache.
func (c *RedisCache) Delete(key string) {
	ctx := context.Background()
	c.client.Del(ctx, c.key(key))
}

// Clear removes all items from the cache.
func (c *RedisCache) Clear() {
	ctx := context.Background()

	// Find all keys with our prefix and delete them
	iter := c.client.Scan(ctx, 0, c.prefix+":*", 100).Iterator()
	var keys []string
	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
	}

	if len(keys) > 0 {
		c.client.Del(ctx, keys...)
	}
}

// Size returns the approximate number of items in the cache.
func (c *RedisCache) Size() int {
	ctx := context.Background()

	var count int
	iter := c.client.Scan(ctx, 0, c.prefix+":*", 100).Iterator()
	for iter.Next(ctx) {
		count++
	}

	return count
}

// Close closes the Redis connection.
func (c *RedisCache) Close() error {
	return c.client.Close()
}
