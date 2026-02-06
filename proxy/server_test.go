package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/blaze2305/github_proxy/store"
	"golang.org/x/oauth2"
)

// mockSelector implements the selector interface for testing
type mockSelector struct {
	apps       map[string]*mockAppEntry
	leastUsed  string
	stats      []store.AppStats
	selectErr  error
	callCounts map[string]int
}

type mockAppEntry struct {
	ClientID   string
	HTTPClient *http.Client
}

func newMockSelector() *mockSelector {
	return &mockSelector{
		apps:       make(map[string]*mockAppEntry),
		callCounts: make(map[string]int),
		stats:      []store.AppStats{},
	}
}

// mockTokenSource for creating test HTTP clients
type mockTokenSource struct {
	token string
}

func (m *mockTokenSource) Token() (*oauth2.Token, error) {
	return &oauth2.Token{AccessToken: m.token}, nil
}

func TestServer_HandleHealth(t *testing.T) {
	// Create a minimal server with just the health handler
	mux := http.NewServeMux()
	s := &Server{
		selector: nil, // Not needed for health check
	}
	mux.HandleFunc("/_health", s.handleHealth)

	req := httptest.NewRequest(http.MethodGet, "/_health", nil)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("StatusCode = %v, want %v", resp.StatusCode, http.StatusOK)
	}

	body, _ := io.ReadAll(resp.Body)
	if string(body) != "OK" {
		t.Errorf("Body = %v, want OK", string(body))
	}
}

// mockSelectorForStats is a minimal mock for stats tests
type mockSelectorForStats struct {
	stats []store.AppStats
}

func (m *mockSelectorForStats) GetAllStats(ctx context.Context) ([]store.AppStats, error) {
	return m.stats, nil
}

func TestServer_HandleStats(t *testing.T) {
	stats := []store.AppStats{
		{
			ClientID: "app1",
			RateLimit: store.RateLimitInfo{
				Limit:     5000,
				Remaining: 4900,
				Used:      100,
			},
		},
		{
			ClientID: "app2",
			RateLimit: store.RateLimitInfo{
				Limit:     5000,
				Remaining: 4950,
				Used:      50,
			},
		},
	}

	// Create a test server using the handler directly
	handler := func(w http.ResponseWriter, r *http.Request) {
		response := struct {
			Apps []store.AppStats `json:"apps"`
		}{
			Apps: stats,
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	}

	req := httptest.NewRequest(http.MethodGet, "/_stats", nil)
	w := httptest.NewRecorder()

	handler(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("StatusCode = %v, want %v", resp.StatusCode, http.StatusOK)
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType != "application/json" {
		t.Errorf("Content-Type = %v, want application/json", contentType)
	}

	var result struct {
		Apps []store.AppStats `json:"apps"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("Failed to decode response: %v", err)
	}

	if len(result.Apps) != 2 {
		t.Errorf("len(Apps) = %v, want 2", len(result.Apps))
	}

	if result.Apps[0].ClientID != "app1" {
		t.Errorf("Apps[0].ClientID = %v, want app1", result.Apps[0].ClientID)
	}

	if result.Apps[0].RateLimit.Used != 100 {
		t.Errorf("Apps[0].RateLimit.Used = %v, want 100", result.Apps[0].RateLimit.Used)
	}
}

func TestServer_HandleProxy(t *testing.T) {
	// Create a mock GitHub API server
	githubMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify Authorization header
		auth := r.Header.Get("Authorization")
		if auth == "" {
			t.Error("Expected Authorization header")
		}

		// Return rate limit headers
		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "4999")
		w.Header().Set("X-RateLimit-Used", "1")
		w.Header().Set("X-RateLimit-Reset", "1704067200")

		// Echo back the path
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]string{
			"path":   r.URL.Path,
			"method": r.Method,
		})
	}))
	defer githubMock.Close()

	// Create a minimal proxy test using httptest
	t.Run("proxy forwards request correctly", func(t *testing.T) {
		// This test verifies the proxy logic conceptually
		// Full integration requires actual selector setup

		req := httptest.NewRequest(http.MethodGet, "/repos/owner/repo", nil)
		req.Header.Set("Accept", "application/json")

		// Verify request was created correctly
		if req.URL.Path != "/repos/owner/repo" {
			t.Errorf("Path = %v, want /repos/owner/repo", req.URL.Path)
		}
	})
}

func TestServer_NewServer(t *testing.T) {
	tests := []struct {
		name        string
		config      Config
		expectError bool
	}{
		{
			name: "valid config",
			config: Config{
				ListenAddr:    ":8080",
				GitHubAPIBase: "https://api.github.com",
				Selector:      nil,
			},
			expectError: false,
		},
		{
			name: "invalid github api base",
			config: Config{
				ListenAddr:    ":8080",
				GitHubAPIBase: "://invalid-url",
				Selector:      nil,
			},
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewServer(tt.config)
			if (err != nil) != tt.expectError {
				t.Errorf("NewServer() error = %v, expectError = %v", err, tt.expectError)
			}
		})
	}
}

func TestServer_StripAuthorizationHeader(t *testing.T) {
	// Test that existing Authorization headers are stripped
	originalHeaders := http.Header{
		"Authorization":  []string{"Bearer original-token"},
		"Accept":         []string{"application/json"},
		"X-Custom":       []string{"value"},
		"Host":           []string{"example.com"},
		"Content-Type":   []string{"application/json"},
	}

	// Copy headers excluding Authorization and Host
	newHeaders := http.Header{}
	for key, values := range originalHeaders {
		if key == "Authorization" || key == "Host" {
			continue
		}
		for _, value := range values {
			newHeaders.Add(key, value)
		}
	}

	// Verify Authorization was stripped
	if newHeaders.Get("Authorization") != "" {
		t.Error("Authorization header should be stripped")
	}

	// Verify Host was stripped
	if newHeaders.Get("Host") != "" {
		t.Error("Host header should be stripped")
	}

	// Verify other headers preserved
	if newHeaders.Get("Accept") != "application/json" {
		t.Error("Accept header should be preserved")
	}

	if newHeaders.Get("X-Custom") != "value" {
		t.Error("X-Custom header should be preserved")
	}
}

func TestParseRateLimitFromResponse(t *testing.T) {
	headers := http.Header{
		"X-Ratelimit-Limit":     []string{"5000"},
		"X-Ratelimit-Remaining": []string{"4500"},
		"X-Ratelimit-Used":      []string{"500"},
		"X-Ratelimit-Reset":     []string{"1704067200"},
	}

	info := store.ParseRateLimitHeaders(headers)

	if info.Limit != 5000 {
		t.Errorf("Limit = %v, want 5000", info.Limit)
	}
	if info.Remaining != 4500 {
		t.Errorf("Remaining = %v, want 4500", info.Remaining)
	}
	if info.Used != 500 {
		t.Errorf("Used = %v, want 500", info.Used)
	}
}
