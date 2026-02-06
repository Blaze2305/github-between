// Package selector provides app selection logic for the proxy.
package selector

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/blaze2305/github_proxy/config"
	"github.com/blaze2305/github_proxy/metrics"
	"github.com/blaze2305/github_proxy/store"
	"github.com/jferrl/go-githubauth"
	"golang.org/x/oauth2"
)

// ErrAllAppsExhausted is returned when all apps have hit their rate limit.
var ErrAllAppsExhausted = errors.New("all apps are rate limit exhausted")

// sharedTransport is a connection-pooled transport shared across all app clients.
var sharedTransport = &http.Transport{
	MaxIdleConns:        1000,
	MaxIdleConnsPerHost: 100,
	MaxConnsPerHost:     0, // unlimited
	IdleConnTimeout:     90 * time.Second,
	DisableCompression:  false,
	ForceAttemptHTTP2:   true,
}

// AppSelector manages multiple GitHub Apps and selects the least-used one for requests.
type AppSelector struct {
	store           store.Store
	apps            map[string]*AppEntry
	circuitBreakers map[string]*CircuitBreaker
	exhaustedUntil  map[string]time.Time // tracks when rate-limited apps can be used again
	cbConfig        CircuitBreakerConfig
	mu              sync.RWMutex
}

// AppEntry holds the OAuth2 client for a GitHub App.
type AppEntry struct {
	Name           string
	ClientID       string
	InstallationID int64
	TokenSource    oauth2.TokenSource
	HTTPClient     *http.Client
}

// New creates a new AppSelector with the given store and app configurations.
func New(ctx context.Context, s store.Store, apps []config.AppConfig, cbConfig CircuitBreakerConfig) (*AppSelector, error) {
	selector := &AppSelector{
		store:           s,
		apps:            make(map[string]*AppEntry),
		circuitBreakers: make(map[string]*CircuitBreaker),
		exhaustedUntil:  make(map[string]time.Time),
		cbConfig:        cbConfig,
	}

	for _, appCfg := range apps {
		entry, err := createAppEntry(ctx, appCfg)
		if err != nil {
			return nil, fmt.Errorf("failed to create app entry for %s: %w", appCfg.ClientID, err)
		}

		selector.apps[appCfg.ClientID] = entry
		selector.circuitBreakers[appCfg.ClientID] = NewCircuitBreaker(appCfg.Name, cbConfig)

		if err := s.RegisterApp(ctx, appCfg.ClientID); err != nil {
			return nil, fmt.Errorf("failed to register app %s: %w", appCfg.ClientID, err)
		}
	}

	return selector, nil
}

// createAppEntry creates an AppEntry from the app configuration.
func createAppEntry(ctx context.Context, appCfg config.AppConfig) (*AppEntry, error) {
	privateKey := appCfg.GetPrivateKeyBytes()

	appTokenSource, err := githubauth.NewApplicationTokenSource(appCfg.ClientID, privateKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create application token source: %w", err)
	}

	installationTokenSource := githubauth.NewInstallationTokenSource(appCfg.InstallationID, appTokenSource)

	// Create HTTP client with oauth2 transport using our shared connection-pooled transport as base
	httpClient := &http.Client{
		Transport: &oauth2.Transport{
			Source: installationTokenSource,
			Base:   sharedTransport,
		},
		Timeout: 30 * time.Second,
	}

	return &AppEntry{
		Name:           appCfg.Name,
		ClientID:       appCfg.ClientID,
		InstallationID: appCfg.InstallationID,
		TokenSource:    installationTokenSource,
		HTTPClient:     httpClient,
	}, nil
}

// SelectApp returns the HTTP client for the least-used app.
// It increments the usage counter for the selected app.
func (s *AppSelector) SelectApp(ctx context.Context) (*AppEntry, error) {
	clientID, err := s.store.GetLeastUsedApp(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get least used app: %w", err)
	}

	// Increment usage count
	if _, err := s.store.IncrementUsage(ctx, clientID); err != nil {
		return nil, fmt.Errorf("failed to increment usage: %w", err)
	}

	s.mu.RLock()
	entry, ok := s.apps[clientID]
	s.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("app not found: %s", clientID)
	}

	return entry, nil
}

// UpdateRateLimit updates the rate limit information for an app.
func (s *AppSelector) UpdateRateLimit(ctx context.Context, clientID string, info store.RateLimitInfo) error {
	return s.store.UpdateRateLimit(ctx, clientID, info)
}

// RecordSuccess records a successful request for circuit breaker.
func (s *AppSelector) RecordSuccess(clientID string) {
	s.mu.RLock()
	cb, ok := s.circuitBreakers[clientID]
	s.mu.RUnlock()

	if ok {
		cb.RecordSuccess()
	}
}

// RecordFailure records a failed request for circuit breaker.
func (s *AppSelector) RecordFailure(clientID string) {
	s.mu.RLock()
	cb, ok := s.circuitBreakers[clientID]
	s.mu.RUnlock()

	if ok {
		cb.RecordFailure()
	}
}

// IsCircuitOpen returns true if the circuit breaker for the app is open.
func (s *AppSelector) IsCircuitOpen(clientID string) bool {
	s.mu.RLock()
	cb, ok := s.circuitBreakers[clientID]
	s.mu.RUnlock()

	if !ok {
		return false
	}
	return !cb.CanExecute()
}

// MarkExhausted marks an app as rate limit exhausted until the given reset time.
func (s *AppSelector) MarkExhausted(clientID string, resetAt time.Time) {
	s.mu.Lock()
	s.exhaustedUntil[clientID] = resetAt
	s.mu.Unlock()

	// Update metrics
	if entry, ok := s.apps[clientID]; ok {
		metrics.AppExhausted.WithLabelValues(entry.Name).Set(1)
	}
}

// IsExhausted returns true if the app is currently rate limit exhausted.
func (s *AppSelector) IsExhausted(clientID string) bool {
	s.mu.RLock()
	resetAt, ok := s.exhaustedUntil[clientID]
	s.mu.RUnlock()

	if !ok {
		return false
	}

	exhausted := time.Now().Before(resetAt)

	// Clear exhausted status and update metrics if recovered
	if !exhausted {
		s.mu.Lock()
		delete(s.exhaustedUntil, clientID)
		s.mu.Unlock()

		if entry, ok := s.apps[clientID]; ok {
			metrics.AppExhausted.WithLabelValues(entry.Name).Set(0)
		}
	}

	return exhausted
}

// GetEarliestResetTime returns the earliest reset time among all exhausted apps.
func (s *AppSelector) GetEarliestResetTime() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var earliest time.Time
	for _, resetAt := range s.exhaustedUntil {
		if earliest.IsZero() || resetAt.Before(earliest) {
			earliest = resetAt
		}
	}
	return earliest
}

// AppCount returns the number of registered apps.
func (s *AppSelector) AppCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.apps)
}

// SelectAppExcluding selects the least-used app, excluding the given client IDs.
// This is used to retry with a different app after rate limit.
func (s *AppSelector) SelectAppExcluding(ctx context.Context, excludeClientIDs ...string) (*AppEntry, error) {
	// Build exclude set
	excludeSet := make(map[string]bool)
	for _, id := range excludeClientIDs {
		excludeSet[id] = true
	}

	// Get all stats to find least used
	allStats, err := s.store.GetAllStats(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get stats: %w", err)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	// Find the least-used available app
	var bestEntry *AppEntry
	bestUsed := -1

	for _, stat := range allStats {
		clientID := stat.ClientID

		// Skip excluded apps
		if excludeSet[clientID] {
			continue
		}

		// Skip unavailable apps (exhausted or circuit open)
		if s.isAppUnavailable(clientID) {
			continue
		}

		entry, ok := s.apps[clientID]
		if !ok {
			continue
		}

		// Select app with lowest rate_limit.used
		if bestEntry == nil || stat.RateLimit.Used < bestUsed {
			bestEntry = entry
			bestUsed = stat.RateLimit.Used
		}
	}

	if bestEntry == nil {
		return nil, ErrAllAppsExhausted
	}

	return bestEntry, nil
}

// isAppUnavailable checks if app is unavailable (exhausted or circuit open).
// Must be called with mu held.
func (s *AppSelector) isAppUnavailable(clientID string) bool {
	// Check exhausted
	if resetAt, ok := s.exhaustedUntil[clientID]; ok {
		if time.Now().Before(resetAt) {
			return true
		}
	}

	// Check circuit breaker
	if cb, ok := s.circuitBreakers[clientID]; ok {
		if !cb.CanExecute() {
			return true
		}
	}

	return false
}

// GetAllStats returns usage statistics for all apps.
func (s *AppSelector) GetAllStats(ctx context.Context) ([]store.AppStats, error) {
	stats, err := s.store.GetAllStats(ctx)
	if err != nil {
		return nil, err
	}

	// Add app names to stats
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range stats {
		if entry, ok := s.apps[stats[i].ClientID]; ok {
			stats[i].Name = entry.Name
		}
	}

	return stats, nil
}

// GetApp returns the AppEntry for the specified client ID.
func (s *AppSelector) GetApp(clientID string) (*AppEntry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.apps[clientID]
	return entry, ok
}

// FetchInitialRateLimits fetches rate limit info for all apps by making a /rate_limit request.
// This populates initial rate limit data on startup and pre-warms connections in parallel.
func (s *AppSelector) FetchInitialRateLimits(ctx context.Context, githubAPIBase string) error {
	s.mu.RLock()
	apps := make(map[string]*AppEntry, len(s.apps))
	for k, v := range s.apps {
		apps[k] = v
	}
	s.mu.RUnlock()

	// Fetch rate limits in parallel to pre-warm all connections
	type result struct {
		clientID string
		name     string
		info     store.RateLimitInfo
		err      error
	}

	results := make(chan result, len(apps))
	var wg sync.WaitGroup

	for clientID, entry := range apps {
		wg.Add(1)
		go func(clientID string, entry *AppEntry) {
			defer wg.Done()

			url := githubAPIBase + "/rate_limit"
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				results <- result{clientID: clientID, name: entry.Name, err: fmt.Errorf("failed to create request: %w", err)}
				return
			}

			resp, err := entry.HTTPClient.Do(req)
			if err != nil {
				results <- result{clientID: clientID, name: entry.Name, err: fmt.Errorf("failed to fetch rate limit: %w", err)}
				return
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				results <- result{clientID: clientID, name: entry.Name, err: fmt.Errorf("rate limit request failed: status %d", resp.StatusCode)}
				return
			}

			rateLimitInfo := store.ParseRateLimitHeaders(resp.Header)
			results <- result{clientID: clientID, name: entry.Name, info: rateLimitInfo}
		}(clientID, entry)
	}

	// Close results channel when all goroutines complete
	go func() {
		wg.Wait()
		close(results)
	}()

	// Collect results and update store
	var firstErr error
	for res := range results {
		if res.err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("app %q: %w", res.name, res.err)
			}
			continue
		}

		if err := s.store.UpdateRateLimit(ctx, res.clientID, res.info); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("failed to update rate limit for app %q: %w", res.name, err)
			}
		}
	}

	return firstErr
}

// Close closes the underlying store.
func (s *AppSelector) Close() error {
	return s.store.Close()
}
