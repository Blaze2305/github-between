// Package proxy provides the HTTP reverse proxy server.
package proxy

import (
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
}

// Config holds the server configuration.
type Config struct {
	ListenAddr    string
	GitHubAPIBase string
	Selector      *selector.AppSelector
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

// handleProxy handles the proxy requests.
func (s *Server) handleProxy(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	ctx := r.Context()

	// Select the least-used app
	app, err := s.selector.SelectApp(ctx)
	if err != nil {
		log.Printf("[REQUEST] %s %s - error selecting app: %v", r.Method, r.URL.Path, err)
		metrics.RequestsTotal.WithLabelValues(r.Method, "503", "").Inc()
		http.Error(w, "failed to select app", http.StatusServiceUnavailable)
		return
	}

	// Build the target URL
	targetURL := *s.githubAPIBase
	targetURL.Path = r.URL.Path
	targetURL.RawQuery = r.URL.RawQuery

	// Create the proxy request
	proxyReq, err := http.NewRequestWithContext(ctx, r.Method, targetURL.String(), r.Body)
	if err != nil {
		log.Printf("[REQUEST] %s %s - app=%q - error creating request: %v", r.Method, r.URL.Path, app.Name, err)
		metrics.RequestsTotal.WithLabelValues(r.Method, "500", app.Name).Inc()
		http.Error(w, "failed to create request", http.StatusInternalServerError)
		return
	}

	// Copy headers from original request (except Authorization and Host)
	for key, values := range r.Header {
		if strings.EqualFold(key, "Authorization") {
			continue
		}
		if strings.EqualFold(key, "Host") {
			continue
		}
		for _, value := range values {
			proxyReq.Header.Add(key, value)
		}
	}

	// Set the host header
	proxyReq.Host = s.githubAPIBase.Host

	// The app's HTTP client will automatically add the Authorization header
	// because it's configured with the oauth2 token source
	resp, err := app.HTTPClient.Do(proxyReq)
	if err != nil {
		log.Printf("[REQUEST] %s %s - app=%q - error proxying: %v", r.Method, r.URL.Path, app.Name, err)
		s.selector.RecordFailure(app.ClientID)
		metrics.RequestsTotal.WithLabelValues(r.Method, "502", app.Name).Inc()
		http.Error(w, "failed to proxy request", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	// Parse and update rate limit information
	rateLimitInfo := store.ParseRateLimitHeaders(resp.Header)
	if err := s.selector.UpdateRateLimit(ctx, app.ClientID, rateLimitInfo); err != nil {
		log.Printf("[REQUEST] %s %s - app=%q - error updating rate limit: %v", r.Method, r.URL.Path, app.Name, err)
		// Don't fail the request, just log the error
	}

	// Record circuit breaker outcome based on response status
	if resp.StatusCode >= 500 {
		s.selector.RecordFailure(app.ClientID)
	} else {
		s.selector.RecordSuccess(app.ClientID)
	}

	// Update rate limit metrics
	metrics.UpdateRateLimitMetrics(app.Name, rateLimitInfo.Limit, rateLimitInfo.Remaining, rateLimitInfo.Used)

	// Copy response headers
	for key, values := range resp.Header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}

	// Write status code
	w.WriteHeader(resp.StatusCode)

	// Copy response body
	io.Copy(w, resp.Body)

	// Record metrics
	duration := time.Since(start)
	statusCode := strconv.Itoa(resp.StatusCode)
	metrics.RequestsTotal.WithLabelValues(r.Method, statusCode, app.Name).Inc()
	metrics.RequestDuration.WithLabelValues(r.Method, app.Name).Observe(duration.Seconds())

	// Log the completed request
	log.Printf("[REQUEST] %s %s - app=%q status=%d duration=%s remaining=%d",
		r.Method, r.URL.Path, app.Name, resp.StatusCode, duration.Round(time.Millisecond), rateLimitInfo.Remaining)
}
