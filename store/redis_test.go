package store

import (
	"context"
	"os"
	"testing"
	"time"
)

func getTestRedisStore(t *testing.T) *RedisStore {
	t.Helper()

	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}

	s, err := NewRedisStore(RedisConfig{
		Addr:   addr,
		Prefix: "ghproxy_test",
	})
	if err != nil {
		t.Skipf("Skipping Redis tests: %v", err)
	}

	// Clean up test keys
	t.Cleanup(func() {
		ctx := context.Background()
		s.client.Del(ctx, s.keyApps())
		// Clean up rate limit keys
		keys, _ := s.client.Keys(ctx, s.prefix+":ratelimit:*").Result()
		if len(keys) > 0 {
			s.client.Del(ctx, keys...)
		}
		s.Close()
	})

	return s
}

func TestRedisStore_RegisterApp(t *testing.T) {
	s := getTestRedisStore(t)
	ctx := context.Background()

	err := s.RegisterApp(ctx, "app1")
	if err != nil {
		t.Fatalf("RegisterApp() error = %v", err)
	}

	// Registering same app again should not error (NX)
	err = s.RegisterApp(ctx, "app1")
	if err != nil {
		t.Fatalf("RegisterApp() duplicate error = %v", err)
	}
}

func TestRedisStore_GetAppStats(t *testing.T) {
	s := getTestRedisStore(t)
	ctx := context.Background()

	// App not found
	_, err := s.GetAppStats(ctx, "nonexistent")
	if err != ErrAppNotFound {
		t.Errorf("GetAppStats() error = %v, want ErrAppNotFound", err)
	}

	// Register and get stats
	s.RegisterApp(ctx, "app1")
	stats, err := s.GetAppStats(ctx, "app1")
	if err != nil {
		t.Fatalf("GetAppStats() error = %v", err)
	}

	if stats.ClientID != "app1" {
		t.Errorf("ClientID = %v, want app1", stats.ClientID)
	}

	if stats.UsageCount != 0 {
		t.Errorf("UsageCount = %v, want 0", stats.UsageCount)
	}
}

func TestRedisStore_IncrementUsage(t *testing.T) {
	s := getTestRedisStore(t)
	ctx := context.Background()

	s.RegisterApp(ctx, "app1")

	// Increment and verify
	count, err := s.IncrementUsage(ctx, "app1")
	if err != nil {
		t.Fatalf("IncrementUsage() error = %v", err)
	}
	if count != 1 {
		t.Errorf("count = %v, want 1", count)
	}

	count, err = s.IncrementUsage(ctx, "app1")
	if err != nil {
		t.Fatalf("IncrementUsage() error = %v", err)
	}
	if count != 2 {
		t.Errorf("count = %v, want 2", count)
	}

	// Verify via stats
	stats, _ := s.GetAppStats(ctx, "app1")
	if stats.UsageCount != 2 {
		t.Errorf("UsageCount = %v, want 2", stats.UsageCount)
	}
}

func TestRedisStore_UpdateRateLimit(t *testing.T) {
	s := getTestRedisStore(t)
	ctx := context.Background()

	s.RegisterApp(ctx, "app1")

	resetTime := time.Now().Add(time.Hour).Truncate(time.Second)
	info := RateLimitInfo{
		Limit:     5000,
		Remaining: 4500,
		Used:      500,
		ResetAt:   resetTime,
	}

	err := s.UpdateRateLimit(ctx, "app1", info)
	if err != nil {
		t.Fatalf("UpdateRateLimit() error = %v", err)
	}

	stats, _ := s.GetAppStats(ctx, "app1")
	if stats.RateLimit.Limit != 5000 {
		t.Errorf("RateLimit.Limit = %v, want 5000", stats.RateLimit.Limit)
	}
	if stats.RateLimit.Remaining != 4500 {
		t.Errorf("RateLimit.Remaining = %v, want 4500", stats.RateLimit.Remaining)
	}
	if stats.RateLimit.Used != 500 {
		t.Errorf("RateLimit.Used = %v, want 500", stats.RateLimit.Used)
	}
}

func TestRedisStore_GetLeastUsedApp(t *testing.T) {
	s := getTestRedisStore(t)
	ctx := context.Background()

	// No apps
	_, err := s.GetLeastUsedApp(ctx)
	if err != ErrNoApps {
		t.Errorf("GetLeastUsedApp() error = %v, want ErrNoApps", err)
	}

	// Single app
	s.RegisterApp(ctx, "app1")
	clientID, err := s.GetLeastUsedApp(ctx)
	if err != nil {
		t.Fatalf("GetLeastUsedApp() error = %v", err)
	}
	if clientID != "app1" {
		t.Errorf("clientID = %v, want app1", clientID)
	}

	// Multiple apps - should return least used
	s.RegisterApp(ctx, "app2")
	s.RegisterApp(ctx, "app3")

	// Increment app1 twice, app2 once
	s.IncrementUsage(ctx, "app1")
	s.IncrementUsage(ctx, "app1")
	s.IncrementUsage(ctx, "app2")

	// app3 should be least used (0)
	clientID, _ = s.GetLeastUsedApp(ctx)
	if clientID != "app3" {
		t.Errorf("clientID = %v, want app3 (least used)", clientID)
	}

	// Increment app3
	s.IncrementUsage(ctx, "app3")

	// Now app2 should be least used (1)
	clientID, _ = s.GetLeastUsedApp(ctx)
	if clientID != "app2" {
		t.Errorf("clientID = %v, want app2 (least used)", clientID)
	}
}

func TestRedisStore_GetAllStats(t *testing.T) {
	s := getTestRedisStore(t)
	ctx := context.Background()

	// Empty store
	stats, err := s.GetAllStats(ctx)
	if err != nil {
		t.Fatalf("GetAllStats() error = %v", err)
	}
	if len(stats) != 0 {
		t.Errorf("len(stats) = %v, want 0", len(stats))
	}

	// Add apps
	s.RegisterApp(ctx, "app1")
	s.RegisterApp(ctx, "app2")
	s.IncrementUsage(ctx, "app1")
	s.IncrementUsage(ctx, "app1")
	s.IncrementUsage(ctx, "app2")

	stats, err = s.GetAllStats(ctx)
	if err != nil {
		t.Fatalf("GetAllStats() error = %v", err)
	}
	if len(stats) != 2 {
		t.Errorf("len(stats) = %v, want 2", len(stats))
	}

	// Verify counts
	statsMap := make(map[string]int64)
	for _, s := range stats {
		statsMap[s.ClientID] = s.UsageCount
	}

	if statsMap["app1"] != 2 {
		t.Errorf("app1 count = %v, want 2", statsMap["app1"])
	}
	if statsMap["app2"] != 1 {
		t.Errorf("app2 count = %v, want 1", statsMap["app2"])
	}
}

func TestRedisStore_Keys(t *testing.T) {
	s := getTestRedisStore(t)

	if s.keyApps() != "ghproxy_test:apps" {
		t.Errorf("keyApps() = %v, want ghproxy_test:apps", s.keyApps())
	}

	if s.keyRateLimit("app1") != "ghproxy_test:ratelimit:app1" {
		t.Errorf("keyRateLimit() = %v, want ghproxy_test:ratelimit:app1", s.keyRateLimit("app1"))
	}
}
