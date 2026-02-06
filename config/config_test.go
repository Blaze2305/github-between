package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestLoad_ValidConfig(t *testing.T) {
	// Create a temporary config file
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	privateKey := "-----BEGIN RSA PRIVATE KEY-----\ntest\n-----END RSA PRIVATE KEY-----"
	encodedKey := base64.StdEncoding.EncodeToString([]byte(privateKey))

	configContent := `{
		"listen_addr": ":9090",
		"github_api_base": "https://api.github.com",
		"store": {
			"type": "in-memeory"
		},
		"apps": [
			{
				"name": "test-app",
				"client_id": "Iv1.test123",
				"installation_id": 12345,
				"private_key": "` + encodedKey + `"
			}
		]
	}`

	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.ListenAddr != ":9090" {
		t.Errorf("ListenAddr = %v, want :9090", cfg.ListenAddr)
	}

	if cfg.GitHubAPIBase != "https://api.github.com" {
		t.Errorf("GitHubAPIBase = %v, want https://api.github.com", cfg.GitHubAPIBase)
	}

	if cfg.Store.Type != InMemoryStore {
		t.Errorf("Store.Type = %v, want %v", cfg.Store.Type, InMemoryStore)
	}

	if len(cfg.Apps) != 1 {
		t.Fatalf("len(Apps) = %v, want 1", len(cfg.Apps))
	}

	if cfg.Apps[0].Name != "test-app" {
		t.Errorf("Apps[0].Name = %v, want test-app", cfg.Apps[0].Name)
	}

	if cfg.Apps[0].ClientID != "Iv1.test123" {
		t.Errorf("Apps[0].ClientID = %v, want Iv1.test123", cfg.Apps[0].ClientID)
	}

	if cfg.Apps[0].InstallationID != 12345 {
		t.Errorf("Apps[0].InstallationID = %v, want 12345", cfg.Apps[0].InstallationID)
	}

	if cfg.Apps[0].PrivateKey != privateKey {
		t.Errorf("Apps[0].PrivateKey = %v, want %v", cfg.Apps[0].PrivateKey, privateKey)
	}
}

func TestLoad_Defaults(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	// Minimal config - should apply defaults
	encodedKey := base64.StdEncoding.EncodeToString([]byte("test-key"))

	configContent := `{
		"apps": [
			{
				"name": "default-app",
				"client_id": "Iv1.test123",
				"installation_id": 12345,
				"private_key": "` + encodedKey + `"
			}
		]
	}`

	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.ListenAddr != ":8080" {
		t.Errorf("ListenAddr = %v, want :8080 (default)", cfg.ListenAddr)
	}

	if cfg.GitHubAPIBase != "https://api.github.com" {
		t.Errorf("GitHubAPIBase = %v, want https://api.github.com (default)", cfg.GitHubAPIBase)
	}

	if cfg.Store.Type != InMemoryStore {
		t.Errorf("Store.Type = %v, want %v (default)", cfg.Store.Type, InMemoryStore)
	}

	if cfg.Store.RedisPrefix != "ghproxy" {
		t.Errorf("Store.RedisPrefix = %v, want ghproxy (default)", cfg.Store.RedisPrefix)
	}
}

func TestLoad_MissingFile(t *testing.T) {
	_, err := Load("/nonexistent/config.json")
	if err == nil {
		t.Error("Load() expected error for missing file")
	}
}

func TestLoad_InvalidJSON(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	if err := os.WriteFile(configPath, []byte("not valid json"), 0644); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	_, err := Load(configPath)
	if err == nil {
		t.Error("Load() expected error for invalid JSON")
	}
}

func TestLoad_NoApps(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	configContent := `{
		"apps": []
	}`

	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	_, err := Load(configPath)
	if err == nil {
		t.Error("Load() expected error for empty apps")
	}
}

func TestLoad_MissingName(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	encodedKey := base64.StdEncoding.EncodeToString([]byte("test"))

	configContent := `{
		"apps": [
			{
				"client_id": "Iv1.test123",
				"installation_id": 12345,
				"private_key": "` + encodedKey + `"
			}
		]
	}`

	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	_, err := Load(configPath)
	if err == nil {
		t.Error("Load() expected error for missing name")
	}
}

func TestLoad_MissingClientID(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	encodedKey := base64.StdEncoding.EncodeToString([]byte("test"))

	configContent := `{
		"apps": [
			{
				"name": "incomplete-app",
				"installation_id": 12345,
				"private_key": "` + encodedKey + `"
			}
		]
	}`

	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	_, err := Load(configPath)
	if err == nil {
		t.Error("Load() expected error for missing client_id")
	}
}

func TestLoad_MissingInstallationID(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	encodedKey := base64.StdEncoding.EncodeToString([]byte("test"))

	configContent := `{
		"apps": [
			{
				"name": "incomplete-app",
				"client_id": "Iv1.test123",
				"private_key": "` + encodedKey + `"
			}
		]
	}`

	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	_, err := Load(configPath)
	if err == nil {
		t.Error("Load() expected error for missing installation_id")
	}
}

func TestLoad_InvalidStoreType(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	encodedKey := base64.StdEncoding.EncodeToString([]byte("test"))

	configContent := `{
		"store": {
			"type": "invalid"
		},
		"apps": [
			{
				"name": "test-app",
				"client_id": "Iv1.test123",
				"installation_id": 12345,
				"private_key": "` + encodedKey + `"
			}
		]
	}`

	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	_, err := Load(configPath)
	if err == nil {
		t.Error("Load() expected error for invalid store type")
	}
}

func TestLoad_RedisMissingAddr(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	encodedKey := base64.StdEncoding.EncodeToString([]byte("test"))

	configContent := `{
		"store": {
			"type": "redis"
		},
		"apps": [
			{
				"name": "test-app",
				"client_id": "Iv1.test123",
				"installation_id": 12345,
				"private_key": "` + encodedKey + `"
			}
		]
	}`

	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	_, err := Load(configPath)
	if err == nil {
		t.Error("Load() expected error for redis without addr")
	}
}

func TestAppConfig_GetPrivateKeyBytes(t *testing.T) {
	app := AppConfig{
		PrivateKey: "test-key",
	}

	bytes := app.GetPrivateKeyBytes()
	if string(bytes) != "test-key" {
		t.Errorf("GetPrivateKeyBytes() = %v, want test-key", string(bytes))
	}
}
