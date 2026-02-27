package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"dev-agent/internal/config"
)

var testEnvKeys = []string{
	"DEV_AGENT_HTTP_BIND_ADDRESS",
	"DEV_AGENT_SYSTEMCTL_COMMAND_TIMEOUT",
	"DEV_AGENT_JOBS_MAX_PER_UNIT_QUEUE",
	"DEV_AGENT_JOBS_MAX_TOTAL_JOBS",
	"DEV_AGENT_JOBS_RETENTION",
	"DEV_AGENT_LOG_LEVEL",
	"DEV_AGENT_METRICS_ENABLED",
	"DEV_AGENT_TLS_ENABLED",
	"DEV_AGENT_TLS_CERT_FILE",
	"DEV_AGENT_TLS_KEY_FILE",
	"DEV_AGENT_TLS_CLIENT_CA_FILE",
	"DEV_AGENT_TLS_CLIENT_AUTH_MODE",
	"DEV_AGENT_FILE_API_ENABLED",
	"DEV_AGENT_FILE_API_ALLOWED_ROOTS",
	"DEV_AGENT_FILE_API_MAX_FILE_SIZE_BYTES",
}

func clearAgentEnv(t *testing.T) {
	t.Helper()
	for _, key := range testEnvKeys {
		old, ok := os.LookupEnv(key)
		if ok {
			_ = os.Unsetenv(key)
			t.Cleanup(func() { _ = os.Setenv(key, old) })
		} else {
			_ = os.Unsetenv(key)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	clearAgentEnv(t)
	cfg, err := config.Load("")
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.HTTP.BindAddress != "0.0.0.0:8080" {
		t.Fatalf("unexpected bind address: %s", cfg.HTTP.BindAddress)
	}
	if cfg.Systemctl.CommandTimeout != 30*time.Second {
		t.Fatalf("unexpected timeout: %s", cfg.Systemctl.CommandTimeout)
	}
	if !cfg.Metrics.Enabled {
		t.Fatalf("expected metrics enabled by default")
	}
	if cfg.FileAPI.Enabled {
		t.Fatalf("expected file_api disabled by default")
	}
	if cfg.FileAPI.MaxFileSizeBytes != 10*1024*1024 {
		t.Fatalf("unexpected default max file size: %d", cfg.FileAPI.MaxFileSizeBytes)
	}
}

func TestLoadWithYAMLAndEnvOverride(t *testing.T) {
	clearAgentEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	yaml := []byte(`http:
  bind_address: "127.0.0.1:9000"
systemctl:
  command_timeout: 45s
jobs:
  max_per_unit_queue: 8
  max_total_jobs: 99
  retention: 12h
log:
  level: "debug"
metrics:
  enabled: false
`)
	if err := os.WriteFile(path, yaml, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("DEV_AGENT_HTTP_BIND_ADDRESS", "127.0.0.1:9100")

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.HTTP.BindAddress != "127.0.0.1:9100" {
		t.Fatalf("env override did not apply, got %s", cfg.HTTP.BindAddress)
	}
	if cfg.Systemctl.CommandTimeout != 45*time.Second {
		t.Fatalf("yaml timeout did not apply, got %s", cfg.Systemctl.CommandTimeout)
	}
	if cfg.Metrics.Enabled {
		t.Fatalf("expected metrics disabled from YAML")
	}
}

func TestLoadInvalidBindAddress(t *testing.T) {
	clearAgentEnv(t)
	t.Setenv("DEV_AGENT_HTTP_BIND_ADDRESS", "invalid")
	_, err := config.Load("")
	if err == nil {
		t.Fatalf("expected validation error")
	}
}

func TestLoadTLSOptionalClientCertMode(t *testing.T) {
	clearAgentEnv(t)
	t.Setenv("DEV_AGENT_TLS_ENABLED", "true")
	t.Setenv("DEV_AGENT_TLS_CERT_FILE", "/etc/dev-agent/tls/server.crt")
	t.Setenv("DEV_AGENT_TLS_KEY_FILE", "/etc/dev-agent/tls/server.key")
	t.Setenv("DEV_AGENT_TLS_CLIENT_CA_FILE", "/etc/dev-agent/tls/client-ca.crt")
	t.Setenv("DEV_AGENT_TLS_CLIENT_AUTH_MODE", "verify_if_given")

	cfg, err := config.Load("")
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if !cfg.TLS.Enabled {
		t.Fatalf("expected TLS enabled")
	}
	if cfg.EffectiveClientAuthMode() != "verify_if_given" {
		t.Fatalf("unexpected effective mode: %s", cfg.EffectiveClientAuthMode())
	}
}

func TestLoadTLSMissingCertKey(t *testing.T) {
	clearAgentEnv(t)
	t.Setenv("DEV_AGENT_TLS_ENABLED", "true")
	_, err := config.Load("")
	if err == nil {
		t.Fatalf("expected validation error")
	}
}

func TestLoadTLSModeRequiresClientCA(t *testing.T) {
	clearAgentEnv(t)
	t.Setenv("DEV_AGENT_TLS_ENABLED", "true")
	t.Setenv("DEV_AGENT_TLS_CERT_FILE", "/etc/dev-agent/tls/server.crt")
	t.Setenv("DEV_AGENT_TLS_KEY_FILE", "/etc/dev-agent/tls/server.key")
	t.Setenv("DEV_AGENT_TLS_CLIENT_AUTH_MODE", "require_and_verify")

	_, err := config.Load("")
	if err == nil {
		t.Fatalf("expected validation error for missing client CA")
	}
}

func TestLoadFileAPIFromEnv(t *testing.T) {
	clearAgentEnv(t)
	t.Setenv("DEV_AGENT_FILE_API_ENABLED", "true")
	t.Setenv("DEV_AGENT_FILE_API_ALLOWED_ROOTS", "/etc/dev-agent,/opt/dev-agent")
	t.Setenv("DEV_AGENT_FILE_API_MAX_FILE_SIZE_BYTES", "2048")

	cfg, err := config.Load("")
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if !cfg.FileAPI.Enabled {
		t.Fatalf("expected file API enabled")
	}
	if len(cfg.FileAPI.AllowedRoots) != 2 {
		t.Fatalf("unexpected allowed roots: %+v", cfg.FileAPI.AllowedRoots)
	}
	if cfg.FileAPI.MaxFileSizeBytes != 2048 {
		t.Fatalf("unexpected max file size: %d", cfg.FileAPI.MaxFileSizeBytes)
	}
}

func TestLoadFileAPIRequiresAllowedRoots(t *testing.T) {
	clearAgentEnv(t)
	t.Setenv("DEV_AGENT_FILE_API_ENABLED", "true")

	_, err := config.Load("")
	if err == nil {
		t.Fatalf("expected validation error")
	}
}
