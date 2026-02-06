package store

import (
	"net/http"
	"strconv"
	"time"
)

// ParseRateLimitHeaders extracts rate limit information from GitHub API response headers.
func ParseRateLimitHeaders(headers http.Header) RateLimitInfo {
	return RateLimitInfo{
		Limit:     parseIntHeader(headers, "X-RateLimit-Limit"),
		Remaining: parseIntHeader(headers, "X-RateLimit-Remaining"),
		Used:      parseIntHeader(headers, "X-RateLimit-Used"),
		ResetAt:   parseUnixTimestamp(headers, "X-RateLimit-Reset"),
	}
}

// parseIntHeader extracts an integer value from the specified header.
func parseIntHeader(headers http.Header, key string) int {
	value := headers.Get(key)
	if value == "" {
		return 0
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0
	}
	return n
}

// parseUnixTimestamp extracts a Unix timestamp from the specified header.
func parseUnixTimestamp(headers http.Header, key string) time.Time {
	value := headers.Get(key)
	if value == "" {
		return time.Time{}
	}
	timestamp, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(timestamp, 0)
}
