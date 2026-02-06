// Package store provides the storage interface and implementations for tracking
// app usage and rate limit information.
package store

import (
	"context"
	"errors"
	"time"
)

// ErrNoApps is returned when no apps are registered in the store.
var ErrNoApps = errors.New("no apps registered in store")

// ErrAppNotFound is returned when the requested app is not found.
var ErrAppNotFound = errors.New("app not found")

// Store defines the interface for app usage and rate limit storage.
type Store interface {
	// RegisterApp adds an app to the store with initial usage count of 0.
	RegisterApp(ctx context.Context, clientID string) error

	// GetAppStats returns usage statistics for a specific app.
	GetAppStats(ctx context.Context, clientID string) (*AppStats, error)

	// IncrementUsage atomically increments the usage count for an app.
	// Returns the new usage count.
	IncrementUsage(ctx context.Context, clientID string) (int64, error)

	// UpdateRateLimit updates the rate limit information for an app.
	UpdateRateLimit(ctx context.Context, clientID string, info RateLimitInfo) error

	// GetLeastUsedApp returns the client ID of the app with the lowest usage count.
	GetLeastUsedApp(ctx context.Context) (string, error)

	// GetAllStats returns usage statistics for all registered apps.
	GetAllStats(ctx context.Context) ([]AppStats, error)

	// Close closes the store and releases any resources.
	Close() error
}

// AppStats represents usage statistics for a single app.
type AppStats struct {
	Name       string        `json:"name"`
	ClientID   string        `json:"client_id"`
	UsageCount int64         `json:"usage_count"`
	RateLimit  RateLimitInfo `json:"rate_limit"`
}

// RateLimitInfo represents GitHub API rate limit information.
type RateLimitInfo struct {
	Limit     int       `json:"limit"`
	Remaining int       `json:"remaining"`
	Used      int       `json:"used"`
	ResetAt   time.Time `json:"reset_at"`
}
