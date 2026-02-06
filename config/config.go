// Package config handles loading and validating the proxy configuration.
package config

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// StoreType represents the type of storage backend.
type StoreType string

const (
	RedisStore    StoreType = "redis"
	InMemoryStore StoreType = "in-memeory"
)

// AppConfig represents a single GitHub App configuration.
type AppConfig struct {
	Name           string `json:"name"`
	ClientID       string `json:"client_id"`
	InstallationID int64  `json:"installation_id"`
	PrivateKey     string `json:"private_key"`
}

// StoreConfig represents the storage backend configuration.
type StoreConfig struct {
	Type        StoreType `json:"type"`
	RedisAddr   string    `json:"redis_addr"`
	RedisPass   string    `json:"redis_pass"`
	RedisDB     int       `json:"redis_db"`
	RedisPrefix string    `json:"redis_prefix"`
}

// CacheConfig represents the response cache configuration.
type CacheConfig struct {
	Enabled    bool   `json:"enabled"`
	Type       string `json:"type"` // "memory" or "redis"
	TTLSeconds int    `json:"ttl_seconds"`
	MaxItems   int    `json:"max_items"` // for memory cache
	RedisAddr  string `json:"redis_addr"`
	RedisPass  string `json:"redis_pass"`
	RedisDB    int    `json:"redis_db"`
}

// Config represents the complete proxy configuration.
type Config struct {
	Apps          []AppConfig `json:"apps"`
	ListenAddr    string      `json:"listen_addr"`
	GitHubAPIBase string      `json:"github_api_base"`
	Store         StoreConfig `json:"store"`
	Cache         CacheConfig `json:"cache"`
}

// Load reads and parses the configuration from the specified file path.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %w", err)
	}

	if err := cfg.decodePrivateKeys(); err != nil {
		return nil, err
	}

	if err := cfg.applyDefaults(); err != nil {
		return nil, err
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}

	return &cfg, nil
}

// decodePrivateKeys decodes base64-encoded private keys for all apps.
func (c *Config) decodePrivateKeys() error {
	for i := range c.Apps {
		if c.Apps[i].PrivateKey == "" {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(c.Apps[i].PrivateKey)
		if err != nil {
			return fmt.Errorf("app[%d]: failed to decode private_key: %w", i, err)
		}
		c.Apps[i].PrivateKey = string(decoded)
	}
	return nil
}

// applyDefaults sets default values for optional configuration fields.
func (c *Config) applyDefaults() error {
	if c.ListenAddr == "" {
		c.ListenAddr = ":8080"
	}
	if c.GitHubAPIBase == "" {
		c.GitHubAPIBase = "https://api.github.com"
	}
	if c.Store.Type == "" {
		c.Store.Type = InMemoryStore
	}
	if c.Store.RedisPrefix == "" {
		c.Store.RedisPrefix = "ghproxy"
	}
	// Cache defaults
	if c.Cache.Type == "" {
		c.Cache.Type = "memory"
	}
	if c.Cache.TTLSeconds <= 0 {
		c.Cache.TTLSeconds = 60
	}
	if c.Cache.MaxItems <= 0 {
		c.Cache.MaxItems = 10000
	}
	return nil
}

// validate checks that all required configuration fields are present.
func (c *Config) validate() error {
	if len(c.Apps) == 0 {
		return errors.New("at least one app must be configured")
	}

	for i, app := range c.Apps {
		if app.Name == "" {
			return fmt.Errorf("app[%d]: name is required", i)
		}
		if app.ClientID == "" {
			return fmt.Errorf("app[%d] %q: client_id is required", i, app.Name)
		}
		if app.InstallationID == 0 {
			return fmt.Errorf("app[%d] %q: installation_id is required", i, app.Name)
		}
	}

	switch c.Store.Type {
	case InMemoryStore, RedisStore:
		// valid
	default:
		return fmt.Errorf("invalid store type: %s (must be '%s' or '%s')", c.Store.Type, InMemoryStore, RedisStore)
	}

	if c.Store.Type == RedisStore && c.Store.RedisAddr == "" {
		return errors.New("redis_addr is required when store type is 'redis'")
	}

	return nil
}

// GetPrivateKeyBytes returns the private key as a byte slice for the specified app.
func (a *AppConfig) GetPrivateKeyBytes() []byte {
	return []byte(a.PrivateKey)
}
