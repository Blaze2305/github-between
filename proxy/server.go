// Package proxy provides the HTTP reverse proxy server.
package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/blaze2305/github_proxy/cache"
	"github.com/blaze2305/github_proxy/metrics"
	"github.com/blaze2305/github_proxy/selector"
	"github.com/blaze2305/github_proxy/store"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Server is the HTTP proxy server.
type Server struct {
	selector      *selector.AppSelector
	githubAPIBase *url.URL
	httpServer    *http.Server
	cache         cache.Cache
}

// Config holds the server configuration.
type Config struct {
	ListenAddr    string
	GitHubAPIBase string
	Selector      *selector.AppSelector
	Cache         cache.Cache // optional, nil disables caching
}

// NewServer creates a new proxy server.
func NewServer(cfg Config) (*Server, error) {
	githubURL, err := url.Parse(cfg.GitHubAPIBase)
	if err != nil {
		return nil, fmt.Errorf("invalid github api base url: %w", err)
	}

	s := &Server{
		selector:      cfg.Selector,
		githubAPIBase: githubURL,
		cache:         cfg.Cache,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/_health", s.handleHealth)
	mux.HandleFunc("/_stats", s.handleStats)
	mux.HandleFunc("/_refresh", s.handleRefresh)
	mux.Handle("/_metrics", promhttp.Handler())
	mux.HandleFunc("/", s.handleProxy)

	s.httpServer = &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           mux,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20, // 1 MB
		ReadHeaderTimeout: 10 * time.Second,
	}

	return s, nil
}

// ListenAndServe starts the HTTP server.
func (s *Server) ListenAndServe() error {
	log.Printf("Starting proxy server on %s", s.httpServer.Addr)
	return s.httpServer.ListenAndServe()
}

// Shutdown gracefully shuts down the server.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpServer.Shutdown(ctx)
}

// handleHealth handles the health check endpoint.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("OK"))
}

// handleStats handles the stats endpoint.
func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	stats, err := s.selector.GetAllStats(ctx)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to get stats: %v", err), http.StatusInternalServerError)
		return
	}

	response := struct {
		Apps []store.AppStats `json:"apps"`
	}{
		Apps: stats,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// handleRefresh handles the refresh endpoint to re-fetch rate limits from GitHub.
func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	log.Println("[REFRESH] Refreshing rate limits from GitHub...")

	if err := s.selector.FetchInitialRateLimits(ctx, s.githubAPIBase.String()); err != nil {
		log.Printf("[REFRESH] Failed to refresh rate limits: %v", err)
		http.Error(w, fmt.Sprintf("failed to refresh rate limits: %v", err), http.StatusInternalServerError)
		return
	}

	log.Println("[REFRESH] Rate limits refreshed successfully")

	// Return updated stats
	stats, err := s.selector.GetAllStats(ctx)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to get stats: %v", err), http.StatusInternalServerError)
		return
	}

	response := struct {
		Message string           `json:"message"`
		Apps    []store.AppStats `json:"apps"`
	}{
		Message: "Rate limits refreshed successfully",
		Apps:    stats,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// handleProxy handles the proxy requests with retry logic for rate limits.
func (s *Server) handleProxy(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	ctx := r.Context()

	// Check cache for GET requests
	cacheKey := cache.Key(r)
	if s.cache != nil && cacheKey != "" {
		if item := s.cache.Get(cacheKey); item != nil {
			// Cache hit
			metrics.CacheHits.WithLabelValues("hit").Inc()
			for key, values := range item.Headers {
				for _, value := range values {
					w.Header().Add(key, value)
				}
			}
			w.Header().Set("X-Cache", "HIT")
			w.WriteHeader(item.StatusCode)
			w.Write(item.Body)

			duration := time.Since(start)
			log.Printf("[REQUEST] %s %s - cache=HIT status=%d duration=%s",
				r.Method, r.URL.Path, item.StatusCode, duration.Round(time.Millisecond))
			return
		}
		metrics.CacheHits.WithLabelValues("miss").Inc()
	}

	// Buffer request body for potential retries
	var bodyBytes []byte
	if r.Body != nil {
		var err error
		bodyBytes, err = io.ReadAll(r.Body)
		if err != nil {
			log.Printf("[REQUEST] %s %s - error reading body: %v", r.Method, r.URL.Path, err)
			metrics.RequestsTotal.WithLabelValues(r.Method, "500", "").Inc()
			http.Error(w, "failed to read request body", http.StatusInternalServerError)
			return
		}
		r.Body.Close()
	}

	// Build the target URL
	targetURL := *s.githubAPIBase
	targetURL.Path = r.URL.Path
	targetURL.RawQuery = r.URL.RawQuery

	// Copy headers (will reuse for retries)
	headers := make(http.Header)
	for key, values := range r.Header {
		if strings.EqualFold(key, "Authorization") || strings.EqualFold(key, "Host") {
			continue
		}
		headers[key] = values
	}

	// Retry loop
	maxAttempts := s.selector.AppCount()
	var excludedApps []string
	var lastApp *selector.AppEntry
	var lastResp *http.Response
	var lastRateLimitInfo store.RateLimitInfo

	for attempt := 0; attempt < maxAttempts; attempt++ {
		// Select app (excluding previously tried apps on retry)
		var app *selector.AppEntry
		var err error

		if attempt == 0 {
			app, err = s.selector.SelectApp(ctx)
		} else {
			app, err = s.selector.SelectAppExcluding(ctx, excludedApps...)
		}

		if err != nil {
			if err == selector.ErrAllAppsExhausted {
				resetTime := s.selector.GetEarliestResetTime()
				retryAfter := int(time.Until(resetTime).Seconds())
				if retryAfter < 1 {
					retryAfter = 60 // default to 60 seconds
				}
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				log.Printf("[REQUEST] %s %s - all apps exhausted, retry after %ds", r.Method, r.URL.Path, retryAfter)
				metrics.RequestsTotal.WithLabelValues(r.Method, "503", "").Inc()
				http.Error(w, fmt.Sprintf("all apps rate limited, retry after %d seconds", retryAfter), http.StatusServiceUnavailable)
			} else {
				log.Printf("[REQUEST] %s %s - error selecting app: %v", r.Method, r.URL.Path, err)
				metrics.RequestsTotal.WithLabelValues(r.Method, "503", "").Inc()
				http.Error(w, "service temporarily unavailable", http.StatusServiceUnavailable)
			}
			return
		}

		lastApp = app
		excludedApps = append(excludedApps, app.ClientID)

		// Create proxy request with buffered body
		var bodyReader io.Reader
		if len(bodyBytes) > 0 {
			bodyReader = strings.NewReader(string(bodyBytes))
		}

		proxyReq, err := http.NewRequestWithContext(ctx, r.Method, targetURL.String(), bodyReader)
		if err != nil {
			log.Printf("[REQUEST] %s %s - app=%q - error creating request: %v", r.Method, r.URL.Path, app.Name, err)
			metrics.RequestsTotal.WithLabelValues(r.Method, "500", app.Name).Inc()
			http.Error(w, "failed to create request", http.StatusInternalServerError)
			return
		}

		// Set headers
		proxyReq.Header = headers.Clone()
		proxyReq.Host = s.githubAPIBase.Host

		// Execute request
		resp, err := app.HTTPClient.Do(proxyReq)
		if err != nil {
			log.Printf("[REQUEST] %s %s - app=%q attempt=%d - error proxying: %v", r.Method, r.URL.Path, app.Name, attempt+1, err)
			s.selector.RecordFailure(app.ClientID)
			continue // retry with another app
		}

		// Parse rate limit info
		rateLimitInfo := store.ParseRateLimitHeaders(resp.Header)
		if updateErr := s.selector.UpdateRateLimit(ctx, app.ClientID, rateLimitInfo); updateErr != nil {
			log.Printf("[REQUEST] %s %s - app=%q - error updating rate limit: %v", r.Method, r.URL.Path, app.Name, updateErr)
		}
		metrics.UpdateRateLimitMetrics(app.Name, rateLimitInfo.Limit, rateLimitInfo.Remaining, rateLimitInfo.Used)

		// Handle rate limit (429) - mark exhausted and retry
		if resp.StatusCode == http.StatusTooManyRequests {
			log.Printf("[REQUEST] %s %s - app=%q attempt=%d - rate limited, retrying with another app", r.Method, r.URL.Path, app.Name, attempt+1)
			s.selector.MarkExhausted(app.ClientID, rateLimitInfo.ResetAt)
			resp.Body.Close()
			continue // retry with another app
		}

		// Handle server errors (5xx) - record failure and retry
		if resp.StatusCode >= 500 {
			log.Printf("[REQUEST] %s %s - app=%q attempt=%d - server error %d, retrying", r.Method, r.URL.Path, app.Name, attempt+1, resp.StatusCode)
			s.selector.RecordFailure(app.ClientID)
			resp.Body.Close()
			continue // retry with another app
		}

		// Success - record and return response
		s.selector.RecordSuccess(app.ClientID)
		lastResp = resp
		lastRateLimitInfo = rateLimitInfo
		break
	}

	// If no successful response after all attempts
	if lastResp == nil {
		log.Printf("[REQUEST] %s %s - all attempts failed", r.Method, r.URL.Path)
		metrics.RequestsTotal.WithLabelValues(r.Method, "502", "").Inc()
		http.Error(w, "all proxy attempts failed", http.StatusBadGateway)
		return
	}
	defer lastResp.Body.Close()

	// Read response body for caching
	respBody, err := io.ReadAll(lastResp.Body)
	if err != nil {
		log.Printf("[REQUEST] %s %s - error reading response: %v", r.Method, r.URL.Path, err)
		metrics.RequestsTotal.WithLabelValues(r.Method, "502", lastApp.Name).Inc()
		http.Error(w, "failed to read response", http.StatusBadGateway)
		return
	}

	// Cache the response for GET requests
	if s.cache != nil && cacheKey != "" && lastResp.StatusCode >= 200 && lastResp.StatusCode < 300 {
		s.cache.Set(cacheKey, respBody, lastResp.Header, lastResp.StatusCode)
	}

	// Copy response headers
	for key, values := range lastResp.Header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.Header().Set("X-Cache", "MISS")

	// Write status code and body
	w.WriteHeader(lastResp.StatusCode)
	io.Copy(w, bytes.NewReader(respBody))

	// Record metrics
	duration := time.Since(start)
	statusCode := strconv.Itoa(lastResp.StatusCode)
	metrics.RequestsTotal.WithLabelValues(r.Method, statusCode, lastApp.Name).Inc()
	metrics.RequestDuration.WithLabelValues(r.Method, lastApp.Name).Observe(duration.Seconds())

	// Log the completed request
	log.Printf("[REQUEST] %s %s - app=%q status=%d duration=%s remaining=%d",
		r.Method, r.URL.Path, lastApp.Name, lastResp.StatusCode, duration.Round(time.Millisecond), lastRateLimitInfo.Remaining)
}
