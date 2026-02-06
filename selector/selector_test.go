package selector

import (
	"context"
	"net/http"
	"testing"

	"github.com/blaze2305/github_proxy/store"
	"golang.org/x/oauth2"
)

// mockStore implements store.Store for testing
type mockStore struct {
	apps       map[string]*store.AppStats
	leastUsed  string
	callCounts map[string]int
}

func newMockStore() *mockStore {
	return &mockStore{
		apps:       make(map[string]*store.AppStats),
		callCounts: make(map[string]int),
	}
}

func (m *mockStore) RegisterApp(ctx context.Context, clientID string) error {
	m.callCounts["RegisterApp"]++
	m.apps[clientID] = &store.AppStats{
		ClientID:   clientID,
		UsageCount: 0,
	}
	if m.leastUsed == "" {
		m.leastUsed = clientID
	}
	return nil
}

func (m *mockStore) GetAppStats(ctx context.Context, clientID string) (*store.AppStats, error) {
	m.callCounts["GetAppStats"]++
	if stats, ok := m.apps[clientID]; ok {
		return stats, nil
	}
	return nil, store.ErrAppNotFound
}

func (m *mockStore) IncrementUsage(ctx context.Context, clientID string) (int64, error) {
	m.callCounts["IncrementUsage"]++
	if stats, ok := m.apps[clientID]; ok {
		stats.UsageCount++
		return stats.UsageCount, nil
	}
	return 0, store.ErrAppNotFound
}

func (m *mockStore) UpdateRateLimit(ctx context.Context, clientID string, info store.RateLimitInfo) error {
	m.callCounts["UpdateRateLimit"]++
	if stats, ok := m.apps[clientID]; ok {
		stats.RateLimit = info
		return nil
	}
	return store.ErrAppNotFound
}

func (m *mockStore) GetLeastUsedApp(ctx context.Context) (string, error) {
	m.callCounts["GetLeastUsedApp"]++
	if m.leastUsed == "" {
		return "", store.ErrNoApps
	}
	return m.leastUsed, nil
}

func (m *mockStore) GetAllStats(ctx context.Context) ([]store.AppStats, error) {
	m.callCounts["GetAllStats"]++
	stats := make([]store.AppStats, 0, len(m.apps))
	for _, s := range m.apps {
		stats = append(stats, *s)
	}
	return stats, nil
}

func (m *mockStore) Close() error {
	m.callCounts["Close"]++
	return nil
}

// mockTokenSource implements oauth2.TokenSource for testing
type mockTokenSource struct{}

func (m *mockTokenSource) Token() (*oauth2.Token, error) {
	return &oauth2.Token{AccessToken: "mock-token"}, nil
}

func TestAppSelector_SelectApp(t *testing.T) {
	ctx := context.Background()
	mockSt := newMockStore()

	// Create selector manually without go-githubauth
	sel := &AppSelector{
		store: mockSt,
		apps:  make(map[string]*AppEntry),
	}

	// Add mock apps
	mockSt.RegisterApp(ctx, "app1")
	mockSt.RegisterApp(ctx, "app2")
	mockSt.leastUsed = "app1"

	sel.apps["app1"] = &AppEntry{
		ClientID:       "app1",
		InstallationID: 123,
		TokenSource:    &mockTokenSource{},
		HTTPClient:     &http.Client{},
	}
	sel.apps["app2"] = &AppEntry{
		ClientID:       "app2",
		InstallationID: 456,
		TokenSource:    &mockTokenSource{},
		HTTPClient:     &http.Client{},
	}

	// Select app
	entry, err := sel.SelectApp(ctx)
	if err != nil {
		t.Fatalf("SelectApp() error = %v", err)
	}

	if entry.ClientID != "app1" {
		t.Errorf("ClientID = %v, want app1", entry.ClientID)
	}

	// Verify store methods were called
	if mockSt.callCounts["GetLeastUsedApp"] != 1 {
		t.Errorf("GetLeastUsedApp called %d times, want 1", mockSt.callCounts["GetLeastUsedApp"])
	}
	if mockSt.callCounts["IncrementUsage"] != 1 {
		t.Errorf("IncrementUsage called %d times, want 1", mockSt.callCounts["IncrementUsage"])
	}
}

func TestAppSelector_SelectApp_NoApps(t *testing.T) {
	ctx := context.Background()
	mockSt := newMockStore()

	sel := &AppSelector{
		store: mockSt,
		apps:  make(map[string]*AppEntry),
	}

	_, err := sel.SelectApp(ctx)
	if err == nil {
		t.Error("SelectApp() expected error for no apps")
	}
}

func TestAppSelector_UpdateRateLimit(t *testing.T) {
	ctx := context.Background()
	mockSt := newMockStore()
	mockSt.RegisterApp(ctx, "app1")

	sel := &AppSelector{
		store: mockSt,
		apps:  make(map[string]*AppEntry),
	}

	info := store.RateLimitInfo{
		Limit:     5000,
		Remaining: 4500,
	}

	err := sel.UpdateRateLimit(ctx, "app1", info)
	if err != nil {
		t.Fatalf("UpdateRateLimit() error = %v", err)
	}

	if mockSt.callCounts["UpdateRateLimit"] != 1 {
		t.Errorf("UpdateRateLimit called %d times, want 1", mockSt.callCounts["UpdateRateLimit"])
	}
}

func TestAppSelector_GetAllStats(t *testing.T) {
	ctx := context.Background()
	mockSt := newMockStore()
	mockSt.RegisterApp(ctx, "app1")
	mockSt.RegisterApp(ctx, "app2")

	sel := &AppSelector{
		store: mockSt,
		apps:  make(map[string]*AppEntry),
	}

	stats, err := sel.GetAllStats(ctx)
	if err != nil {
		t.Fatalf("GetAllStats() error = %v", err)
	}

	if len(stats) != 2 {
		t.Errorf("len(stats) = %v, want 2", len(stats))
	}
}

func TestAppSelector_GetApp(t *testing.T) {
	sel := &AppSelector{
		apps: make(map[string]*AppEntry),
	}

	sel.apps["app1"] = &AppEntry{
		ClientID: "app1",
	}

	// Found
	entry, ok := sel.GetApp("app1")
	if !ok {
		t.Error("GetApp() expected to find app1")
	}
	if entry.ClientID != "app1" {
		t.Errorf("ClientID = %v, want app1", entry.ClientID)
	}

	// Not found
	_, ok = sel.GetApp("nonexistent")
	if ok {
		t.Error("GetApp() expected to not find nonexistent")
	}
}

func TestAppSelector_Close(t *testing.T) {
	mockSt := newMockStore()
	sel := &AppSelector{
		store: mockSt,
		apps:  make(map[string]*AppEntry),
	}

	err := sel.Close()
	if err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	if mockSt.callCounts["Close"] != 1 {
		t.Errorf("Close called %d times, want 1", mockSt.callCounts["Close"])
	}
}
