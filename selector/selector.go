// Package selector provides app selection logic for the proxy.
package selector

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/blaze2305/github_proxy/config"
	"github.com/blaze2305/github_proxy/store"
	"github.com/jferrl/go-githubauth"
	"golang.org/x/oauth2"
)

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
