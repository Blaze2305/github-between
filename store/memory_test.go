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

	if stats.UsageCount != 0 {
		t.Errorf("UsageCount = %v, want 0", stats.UsageCount)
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

	// Verify via stats
	stats, _ := s.GetAppStats(ctx, "app1")
	if stats.UsageCount != 2 {
		t.Errorf("UsageCount = %v, want 2", stats.UsageCount)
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

	// Increment app3 twice (now 2)
	s.IncrementUsage(ctx, "app3")
	s.IncrementUsage(ctx, "app3")

	// Now app2 should be least used (1 < 2 for app1 and app3)
	clientID, _ = s.GetLeastUsedApp(ctx)
	if clientID != "app2" {
		t.Errorf("clientID = %v, want app2 (least used with count 1)", clientID)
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

func TestMemoryStore_Concurrent(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	defer s.Close()

	s.RegisterApp(ctx, "app1")
	s.RegisterApp(ctx, "app2")

	// Concurrent increments
	var wg sync.WaitGroup
	numGoroutines := 100
	incrementsPerGoroutine := 100

	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < incrementsPerGoroutine; j++ {
				s.IncrementUsage(ctx, "app1")
				s.IncrementUsage(ctx, "app2")
			}
		}()
	}

	wg.Wait()

	expectedCount := int64(numGoroutines * incrementsPerGoroutine)

	stats1, _ := s.GetAppStats(ctx, "app1")
	if stats1.UsageCount != expectedCount {
		t.Errorf("app1 count = %v, want %v", stats1.UsageCount, expectedCount)
	}

	stats2, _ := s.GetAppStats(ctx, "app2")
	if stats2.UsageCount != expectedCount {
		t.Errorf("app2 count = %v, want %v", stats2.UsageCount, expectedCount)
	}
}

func TestMemoryStore_Close(t *testing.T) {
	s := NewMemoryStore()
	err := s.Close()
	if err != nil {
		t.Errorf("Close() error = %v", err)
	}
}
