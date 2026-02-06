package store

import (
	"net/http"
	"testing"
	"time"
)

func TestParseRateLimitHeaders(t *testing.T) {
	tests := []struct {
		name     string
		headers  http.Header
		expected RateLimitInfo
	}{
		{
			name: "all headers present",
			headers: http.Header{
				"X-Ratelimit-Limit":     []string{"5000"},
				"X-Ratelimit-Remaining": []string{"4500"},
				"X-Ratelimit-Used":      []string{"500"},
				"X-Ratelimit-Reset":     []string{"1704067200"}, // 2024-01-01 00:00:00 UTC
			},
			expected: RateLimitInfo{
				Limit:     5000,
				Remaining: 4500,
				Used:      500,
				ResetAt:   time.Unix(1704067200, 0),
			},
		},
		{
			name:    "empty headers",
			headers: http.Header{},
			expected: RateLimitInfo{
				Limit:     0,
				Remaining: 0,
				Used:      0,
				ResetAt:   time.Time{},
			},
		},
		{
			name: "partial headers",
			headers: http.Header{
				"X-Ratelimit-Limit":     []string{"5000"},
				"X-Ratelimit-Remaining": []string{"4500"},
			},
			expected: RateLimitInfo{
				Limit:     5000,
				Remaining: 4500,
				Used:      0,
				ResetAt:   time.Time{},
			},
		},
		{
			name: "invalid values",
			headers: http.Header{
				"X-RateLimit-Limit":     []string{"not-a-number"},
				"X-RateLimit-Remaining": []string{"abc"},
				"X-RateLimit-Used":      []string{"xyz"},
				"X-RateLimit-Reset":     []string{"invalid"},
			},
			expected: RateLimitInfo{
				Limit:     0,
				Remaining: 0,
				Used:      0,
				ResetAt:   time.Time{},
			},
		},
		{
			name: "canonical header names",
			headers: http.Header{
				"X-Ratelimit-Limit":     []string{"5000"},
				"X-Ratelimit-Remaining": []string{"4500"},
			},
			expected: RateLimitInfo{
				Limit:     5000,
				Remaining: 4500,
				Used:      0,
				ResetAt:   time.Time{},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseRateLimitHeaders(tt.headers)

			if result.Limit != tt.expected.Limit {
				t.Errorf("Limit = %v, want %v", result.Limit, tt.expected.Limit)
			}
			if result.Remaining != tt.expected.Remaining {
				t.Errorf("Remaining = %v, want %v", result.Remaining, tt.expected.Remaining)
			}
			if result.Used != tt.expected.Used {
				t.Errorf("Used = %v, want %v", result.Used, tt.expected.Used)
			}
			if !result.ResetAt.Equal(tt.expected.ResetAt) {
				t.Errorf("ResetAt = %v, want %v", result.ResetAt, tt.expected.ResetAt)
			}
		})
	}
}

func TestParseIntHeader(t *testing.T) {
	tests := []struct {
		name     string
		headers  http.Header
		key      string
		expected int
	}{
		{
			name:     "valid integer",
			headers:  http.Header{"X-Test": []string{"123"}},
			key:      "X-Test",
			expected: 123,
		},
		{
			name:     "zero",
			headers:  http.Header{"X-Test": []string{"0"}},
			key:      "X-Test",
			expected: 0,
		},
		{
			name:     "missing header",
			headers:  http.Header{},
			key:      "X-Test",
			expected: 0,
		},
		{
			name:     "invalid integer",
			headers:  http.Header{"X-Test": []string{"abc"}},
			key:      "X-Test",
			expected: 0,
		},
		{
			name:     "negative integer",
			headers:  http.Header{"X-Test": []string{"-100"}},
			key:      "X-Test",
			expected: -100,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseIntHeader(tt.headers, tt.key)
			if result != tt.expected {
				t.Errorf("parseIntHeader() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestParseUnixTimestamp(t *testing.T) {
	tests := []struct {
		name     string
		headers  http.Header
		key      string
		expected time.Time
	}{
		{
			name:     "valid timestamp",
			headers:  http.Header{"X-Reset": []string{"1704067200"}},
			key:      "X-Reset",
			expected: time.Unix(1704067200, 0),
		},
		{
			name:     "missing header",
			headers:  http.Header{},
			key:      "X-Reset",
			expected: time.Time{},
		},
		{
			name:     "invalid timestamp",
			headers:  http.Header{"X-Reset": []string{"not-a-timestamp"}},
			key:      "X-Reset",
			expected: time.Time{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseUnixTimestamp(tt.headers, tt.key)
			if !result.Equal(tt.expected) {
				t.Errorf("parseUnixTimestamp() = %v, want %v", result, tt.expected)
			}
		})
	}
}
