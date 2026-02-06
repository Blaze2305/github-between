// Package selector provides app selection logic for the proxy.
package selector

import (
	"context"
	"fmt"
	"net/http"
	"sync"

	"github.com/blaze2305/github_proxy/config"
	"github.com/blaze2305/github_proxy/store"
	"github.com/jferrl/go-githubauth"
	"golang.org/x/oauth2"
)

// AppSelector manages multiple GitHub Apps and selects the least-used one for requests.
type AppSelector struct {
	store store.Store
	apps  map[string]*AppEntry
	mu    sync.RWMutex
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
func New(ctx context.Context, s store.Store, apps []config.AppConfig) (*AppSelector, error) {
	selector := &AppSelector{
		store: s,
		apps:  make(map[string]*AppEntry),
	}

	for _, appCfg := range apps {
		entry, err := createAppEntry(ctx, appCfg)
		if err != nil {
			return nil, fmt.Errorf("failed to create app entry for %s: %w", appCfg.ClientID, err)
		}

		selector.apps[appCfg.ClientID] = entry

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
	httpClient := oauth2.NewClient(ctx, installationTokenSource)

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
// This populates initial rate limit data on startup.
func (s *AppSelector) FetchInitialRateLimits(ctx context.Context, githubAPIBase string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for clientID, entry := range s.apps {
		url := githubAPIBase + "/rate_limit"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return fmt.Errorf("failed to create request for app %q: %w", entry.Name, err)
		}

		resp, err := entry.HTTPClient.Do(req)
		if err != nil {
			return fmt.Errorf("failed to fetch rate limit for app %q: %w", entry.Name, err)
		}
		resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("rate limit request failed for app %q: status %d", entry.Name, resp.StatusCode)
		}

		rateLimitInfo := store.ParseRateLimitHeaders(resp.Header)
		if err := s.store.UpdateRateLimit(ctx, clientID, rateLimitInfo); err != nil {
			return fmt.Errorf("failed to update rate limit for app %q: %w", entry.Name, err)
		}
	}

	return nil
}

// Close closes the underlying store.
func (s *AppSelector) Close() error {
	return s.store.Close()
}
