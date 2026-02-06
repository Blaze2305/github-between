// Package cache provides response caching for the GitHub proxy.
package cache

import (
	"net/http"
	"time"
)

// Item represents a cached response.
type Item struct {
	Body       []byte
	Headers    http.Header
	StatusCode int
	CreatedAt  time.Time
	ExpiresAt  time.Time
}

// IsExpired returns true if the cache item has expired.
func (i *Item) IsExpired() bool {
	return time.Now().After(i.ExpiresAt)
}

// Cache is the interface for response caching.
type Cache interface {
	// Get retrieves an item from the cache. Returns nil if not found or expired.
	Get(key string) *Item

	// Set stores an item in the cache.
	Set(key string, body []byte, headers http.Header, statusCode int)

	// Delete removes an item from the cache.
	Delete(key string)

	// Clear removes all items from the cache.
	Clear()

	// Size returns the number of items in the cache.
	Size() int

	// Close closes the cache and releases resources.
	Close() error
}

// Key generates a cache key from a request.
// Only GET requests are cacheable.
func Key(r *http.Request) string {
	if r.Method != http.MethodGet {
		return ""
	}
	return r.URL.Path + "?" + r.URL.RawQuery
}
