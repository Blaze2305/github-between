package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/blaze2305/github_proxy/cache"
	"github.com/blaze2305/github_proxy/config"
	"github.com/blaze2305/github_proxy/proxy"
	"github.com/blaze2305/github_proxy/selector"
	"github.com/blaze2305/github_proxy/store"
)

func main() {
	configPath := flag.String("config", "config.json", "path to configuration file")
	flag.Parse()

	if err := run(*configPath); err != nil {
		log.Fatalf("Error: %v", err)
	}
}

func run(configPath string) error {
	// Load configuration
	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	log.Printf("Loaded configuration with %d apps", len(cfg.Apps))

	// Create store
	st, err := createStore(cfg.Store)
	if err != nil {
		return fmt.Errorf("failed to create store: %w", err)
	}
	defer st.Close()

	log.Printf("Using %s store", cfg.Store.Type)

	// Create app selector with circuit breaker config
	ctx := context.Background()
	cbConfig := selector.DefaultCircuitBreakerConfig()
	sel, err := selector.New(ctx, st, cfg.Apps, cbConfig)
	if err != nil {
		return fmt.Errorf("failed to create selector: %w", err)
	}
	defer sel.Close()

	// Fetch initial rate limits for all apps
	log.Println("Fetching initial rate limits...")
	if err := sel.FetchInitialRateLimits(ctx, cfg.GitHubAPIBase); err != nil {
		return fmt.Errorf("failed to fetch initial rate limits: %w", err)
	}
	log.Println("Initial rate limits fetched successfully")

	// Create cache if enabled
	var responseCache cache.Cache
	if cfg.Cache.Enabled {
		var err error
		responseCache, err = createCache(cfg.Cache)
		if err != nil {
			return fmt.Errorf("failed to create cache: %w", err)
		}
		defer responseCache.Close()
		log.Printf("Response cache enabled (type=%s, ttl=%ds)", cfg.Cache.Type, cfg.Cache.TTLSeconds)
	}

	// Create proxy server
	srv, err := proxy.NewServer(proxy.Config{
		ListenAddr:    cfg.ListenAddr,
		GitHubAPIBase: cfg.GitHubAPIBase,
		Selector:      sel,
		Cache:         responseCache,
	})
	if err != nil {
		return fmt.Errorf("failed to create server: %w", err)
	}

	// Handle graceful shutdown
	done := make(chan error, 1)
	go func() {
		done <- srv.ListenAndServe()
	}()

	// Wait for interrupt signal
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case <-quit:
		log.Println("Shutting down server...")
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	case err := <-done:
		return err
	}
}

func createStore(cfg config.StoreConfig) (store.Store, error) {
	switch cfg.Type {
	case config.InMemoryStore:
		return store.NewMemoryStore(), nil
	case config.RedisStore:
		return store.NewRedisStore(store.RedisConfig{
			Addr:     cfg.RedisAddr,
			Password: cfg.RedisPass,
			DB:       cfg.RedisDB,
			Prefix:   cfg.RedisPrefix,
		})
	default:
		return nil, fmt.Errorf("unknown store type: %s", cfg.Type)
	}
}

func createCache(cfg config.CacheConfig) (cache.Cache, error) {
	ttl := time.Duration(cfg.TTLSeconds) * time.Second

	switch cfg.Type {
	case "memory":
		return cache.NewMemoryCache(cache.MemoryConfig{
			TTL:      ttl,
			MaxItems: cfg.MaxItems,
		}), nil
	case "redis":
		return cache.NewRedisCache(cache.RedisConfig{
			Addr:     cfg.RedisAddr,
			Password: cfg.RedisPass,
			DB:       cfg.RedisDB,
			TTL:      ttl,
		})
	default:
		return nil, fmt.Errorf("unknown cache type: %s", cfg.Type)
	}
}
