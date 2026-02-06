package store

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestMemoryStore_RegisterApp(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	defer s.Close()

	err := s.RegisterApp(ctx, "app1")
	if err != nil {
		t.Fatalf("RegisterApp() error = %v", err)
	}

	// Registering same app again should not error
	err = s.RegisterApp(ctx, "app1")
	if err != nil {
		t.Fatalf("RegisterApp() duplicate error = %v", err)
	}
}

func TestMemoryStore_GetAppStats(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	defer s.Close()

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

}

func TestMemoryStore_IncrementUsage(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	defer s.Close()

	// App not found
	_, err := s.IncrementUsage(ctx, "nonexistent")
	if err != ErrAppNotFound {
		t.Errorf("IncrementUsage() error = %v, want ErrAppNotFound", err)
	}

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

}

func TestMemoryStore_UpdateRateLimit(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	defer s.Close()

	// App not found
	err := s.UpdateRateLimit(ctx, "nonexistent", RateLimitInfo{})
	if err != ErrAppNotFound {
		t.Errorf("UpdateRateLimit() error = %v, want ErrAppNotFound", err)
	}

	s.RegisterApp(ctx, "app1")

	resetTime := time.Now().Add(time.Hour)
	info := RateLimitInfo{
		Limit:     5000,
		Remaining: 4500,
		Used:      500,
		ResetAt:   resetTime,
	}

	err = s.UpdateRateLimit(ctx, "app1", info)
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

func TestMemoryStore_GetLeastUsedApp(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	defer s.Close()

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

	// Multiple apps - should return app with lowest rate_limit.used
	s.RegisterApp(ctx, "app2")
	s.RegisterApp(ctx, "app3")

	// Set rate limits: app1=200, app2=100, app3=50
	s.UpdateRateLimit(ctx, "app1", RateLimitInfo{Limit: 5000, Remaining: 4800, Used: 200})
	s.UpdateRateLimit(ctx, "app2", RateLimitInfo{Limit: 5000, Remaining: 4900, Used: 100})
	s.UpdateRateLimit(ctx, "app3", RateLimitInfo{Limit: 5000, Remaining: 4950, Used: 50})

	// app3 should be selected (lowest Used=50)
	clientID, _ = s.GetLeastUsedApp(ctx)
	if clientID != "app3" {
		t.Errorf("clientID = %v, want app3 (lowest rate_limit.used)", clientID)
	}

	// Update app3 to have higher used (300)
	s.UpdateRateLimit(ctx, "app3", RateLimitInfo{Limit: 5000, Remaining: 4700, Used: 300})

	// Now app2 should be selected (lowest Used=100)
	clientID, _ = s.GetLeastUsedApp(ctx)
	if clientID != "app2" {
		t.Errorf("clientID = %v, want app2 (lowest rate_limit.used=100)", clientID)
	}
}

func TestMemoryStore_GetAllStats(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	defer s.Close()

	// Empty store
	stats, err := s.GetAllStats(ctx)
	if err != nil {
		t.Fatalf("GetAllStats() error = %v", err)
	}
	if len(stats) != 0 {
		t.Errorf("len(stats) = %v, want 0", len(stats))
	}

	// Add apps with rate limits
	s.RegisterApp(ctx, "app1")
	s.RegisterApp(ctx, "app2")
	s.UpdateRateLimit(ctx, "app1", RateLimitInfo{Limit: 5000, Remaining: 4800, Used: 200})
	s.UpdateRateLimit(ctx, "app2", RateLimitInfo{Limit: 5000, Remaining: 4900, Used: 100})

	stats, err = s.GetAllStats(ctx)
	if err != nil {
		t.Fatalf("GetAllStats() error = %v", err)
	}
	if len(stats) != 2 {
		t.Errorf("len(stats) = %v, want 2", len(stats))
	}

	// Verify rate limits
	statsMap := make(map[string]int)
	for _, s := range stats {
		statsMap[s.ClientID] = s.RateLimit.Used
	}

	if statsMap["app1"] != 200 {
		t.Errorf("app1 RateLimit.Used = %v, want 200", statsMap["app1"])
	}
	if statsMap["app2"] != 100 {
		t.Errorf("app2 RateLimit.Used = %v, want 100", statsMap["app2"])
	}
}

func TestMemoryStore_Concurrent(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	defer s.Close()

	s.RegisterApp(ctx, "app1")
	s.RegisterApp(ctx, "app2")

	// Concurrent rate limit updates
	var wg sync.WaitGroup
	numGoroutines := 100

	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// Update rate limits concurrently
			s.UpdateRateLimit(ctx, "app1", RateLimitInfo{Limit: 5000, Remaining: 5000 - i, Used: i})
			s.UpdateRateLimit(ctx, "app2", RateLimitInfo{Limit: 5000, Remaining: 5000 - i, Used: i})
		}(i)
	}

	wg.Wait()

	// Just verify no errors and stats can be retrieved
	_, err := s.GetAppStats(ctx, "app1")
	if err != nil {
		t.Errorf("GetAppStats(app1) error = %v", err)
	}

	_, err = s.GetAppStats(ctx, "app2")
	if err != nil {
		t.Errorf("GetAppStats(app2) error = %v", err)
	}
}

func TestMemoryStore_Close(t *testing.T) {
	s := NewMemoryStore()
	err := s.Close()
	if err != nil {
		t.Errorf("Close() error = %v", err)
	}
}
