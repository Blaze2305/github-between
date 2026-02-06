package cache

import (
	"net/http"
	"sync"
	"time"
)

// MemoryCache is an in-memory response cache.
type MemoryCache struct {
	mu       sync.RWMutex
	items    map[string]*Item
	ttl      time.Duration
	maxItems int
	stopCh   chan struct{}
}

// MemoryConfig holds in-memory cache configuration.
type MemoryConfig struct {
	TTL      time.Duration
	MaxItems int
}

// NewMemoryCache creates a new in-memory cache.
func NewMemoryCache(cfg MemoryConfig) *MemoryCache {
	if cfg.TTL <= 0 {
		cfg.TTL = 60 * time.Second
	}
	if cfg.MaxItems <= 0 {
		cfg.MaxItems = 10000
	}

	c := &MemoryCache{
		items:    make(map[string]*Item),
		ttl:      cfg.TTL,
		maxItems: cfg.MaxItems,
		stopCh:   make(chan struct{}),
	}

	// Start background cleanup goroutine
	go c.cleanupLoop()

	return c
}

// Get retrieves an item from the cache.
func (c *MemoryCache) Get(key string) *Item {
	c.mu.RLock()
	item, ok := c.items[key]
	c.mu.RUnlock()

	if !ok {
		return nil
	}

	if item.IsExpired() {
		c.mu.Lock()
		delete(c.items, key)
		c.mu.Unlock()
		return nil
	}

	return item
}

// Set stores an item in the cache.
func (c *MemoryCache) Set(key string, body []byte, headers http.Header, statusCode int) {
	// Only cache successful responses
	if statusCode < 200 || statusCode >= 300 {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// Evict oldest items if at capacity
	if len(c.items) >= c.maxItems {
		c.evictOldest()
	}

	now := time.Now()
	c.items[key] = &Item{
		Body:       body,
		Headers:    headers.Clone(),
		StatusCode: statusCode,
		CreatedAt:  now,
		ExpiresAt:  now.Add(c.ttl),
	}
}

// Delete removes an item from the cache.
func (c *MemoryCache) Delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.items, key)
}

// Clear removes all items from the cache.
func (c *MemoryCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = make(map[string]*Item)
}

// Size returns the number of items in the cache.
func (c *MemoryCache) Size() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.items)
}

// Close stops the cleanup goroutine.
func (c *MemoryCache) Close() error {
	close(c.stopCh)
	return nil
}

// evictOldest removes the oldest 10% of items.
// Must be called with lock held.
func (c *MemoryCache) evictOldest() {
	toRemove := len(c.items) / 10
	if toRemove < 1 {
		toRemove = 1
	}

	var oldest []string
	var oldestTimes []time.Time

	for key, item := range c.items {
		if len(oldest) < toRemove {
			oldest = append(oldest, key)
			oldestTimes = append(oldestTimes, item.CreatedAt)
		} else {
			for i, t := range oldestTimes {
				if item.CreatedAt.Before(t) {
					oldest[i] = key
					oldestTimes[i] = item.CreatedAt
					break
				}
			}
		}
	}

	for _, key := range oldest {
		delete(c.items, key)
	}
}

// cleanupLoop periodically removes expired items.
func (c *MemoryCache) cleanupLoop() {
	ticker := time.NewTicker(c.ttl / 2)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			c.cleanup()
		case <-c.stopCh:
			return
		}
	}
}

// cleanup removes expired items.
func (c *MemoryCache) cleanup() {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	for key, item := range c.items {
		if now.After(item.ExpiresAt) {
			delete(c.items, key)
		}
	}
}
