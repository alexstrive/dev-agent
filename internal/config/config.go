package config

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	HTTP struct {
		BindAddress string `yaml:"bind_address"`
	} `yaml:"http"`
	Systemctl struct {
		CommandTimeout time.Duration `yaml:"command_timeout"`
	} `yaml:"systemctl"`
	Jobs struct {
		MaxPerUnitQueue int           `yaml:"max_per_unit_queue"`
		MaxTotalJobs    int           `yaml:"max_total_jobs"`
		Retention       time.Duration `yaml:"retention"`
	} `yaml:"jobs"`
	Log struct {
		Level string `yaml:"level"`
	} `yaml:"log"`
	Metrics struct {
		Enabled bool `yaml:"enabled"`
	} `yaml:"metrics"`
	TLS struct {
		Enabled        bool   `yaml:"enabled"`
		CertFile       string `yaml:"cert_file"`
		KeyFile        string `yaml:"key_file"`
		ClientCAFile   string `yaml:"client_ca_file"`
		ClientAuthMode string `yaml:"client_auth_mode"`
	} `yaml:"tls"`
	FileAPI struct {
		Enabled          bool     `yaml:"enabled"`
		AllowedRoots     []string `yaml:"allowed_roots"`
		MaxFileSizeBytes int64    `yaml:"max_file_size_bytes"`
	} `yaml:"file_api"`
}

func Default() Config {
	var cfg Config
	cfg.HTTP.BindAddress = "0.0.0.0:8080"
	cfg.Systemctl.CommandTimeout = 30 * time.Second
	cfg.Jobs.MaxPerUnitQueue = 100
	cfg.Jobs.MaxTotalJobs = 10000
	cfg.Jobs.Retention = 24 * time.Hour
	cfg.Log.Level = "info"
	cfg.Metrics.Enabled = true
	cfg.TLS.Enabled = false
	cfg.FileAPI.Enabled = false
	cfg.FileAPI.MaxFileSizeBytes = 10 * 1024 * 1024
	return cfg
}

func Load(path string) (Config, error) {
	cfg := Default()

	if strings.TrimSpace(path) != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return Config{}, fmt.Errorf("read config: %w", err)
		}
		if err := yaml.Unmarshal(b, &cfg); err != nil {
			return Config{}, fmt.Errorf("parse config yaml: %w", err)
		}
	}

	if err := applyEnvOverrides(&cfg); err != nil {
		return Config{}, err
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	if strings.TrimSpace(c.HTTP.BindAddress) == "" {
		return errors.New("http.bind_address must not be empty")
	}
	if _, _, err := net.SplitHostPort(c.HTTP.BindAddress); err != nil {
		return fmt.Errorf("http.bind_address must be host:port: %w", err)
	}
	if c.Systemctl.CommandTimeout <= 0 {
		return errors.New("systemctl.command_timeout must be > 0")
	}
	if c.Jobs.MaxPerUnitQueue <= 0 {
		return errors.New("jobs.max_per_unit_queue must be > 0")
	}
	if c.Jobs.MaxTotalJobs <= 0 {
		return errors.New("jobs.max_total_jobs must be > 0")
	}
	if c.Jobs.Retention <= 0 {
		return errors.New("jobs.retention must be > 0")
	}
	if strings.TrimSpace(c.Log.Level) == "" {
		return errors.New("log.level must not be empty")
	}
	if c.TLS.Enabled {
		if strings.TrimSpace(c.TLS.CertFile) == "" {
			return errors.New("tls.cert_file must be set when tls.enabled is true")
		}
		if strings.TrimSpace(c.TLS.KeyFile) == "" {
			return errors.New("tls.key_file must be set when tls.enabled is true")
		}
		mode := c.EffectiveClientAuthMode()
		if _, err := clientAuthFromMode(mode); err != nil {
			return err
		}
		if modeRequiresClientCA(mode) && strings.TrimSpace(c.TLS.ClientCAFile) == "" {
			return fmt.Errorf("tls.client_ca_file must be set for tls.client_auth_mode=%q", mode)
		}
	}
	if c.FileAPI.Enabled {
		if len(c.FileAPI.AllowedRoots) == 0 {
			return errors.New("file_api.allowed_roots must be set when file_api.enabled is true")
		}
		for _, root := range c.FileAPI.AllowedRoots {
			trimmed := strings.TrimSpace(root)
			if trimmed == "" {
				return errors.New("file_api.allowed_roots must not contain empty values")
			}
			if !filepath.IsAbs(trimmed) {
				return fmt.Errorf("file_api.allowed_roots value %q must be an absolute path", trimmed)
			}
		}
	}
	if c.FileAPI.MaxFileSizeBytes <= 0 {
		return errors.New("file_api.max_file_size_bytes must be > 0")
	}
	return nil
}

func (c Config) EffectiveClientAuthMode() string {
	mode := strings.ToLower(strings.TrimSpace(c.TLS.ClientAuthMode))
	if mode != "" {
		return mode
	}
	if strings.TrimSpace(c.TLS.ClientCAFile) != "" {
		return "verify_if_given"
	}
	return "none"
}

func (c Config) TLSClientAuthType() (tls.ClientAuthType, error) {
	return clientAuthFromMode(c.EffectiveClientAuthMode())
}

func clientAuthFromMode(mode string) (tls.ClientAuthType, error) {
	switch mode {
	case "none":
		return tls.NoClientCert, nil
	case "request":
		return tls.RequestClientCert, nil
	case "require_any":
		return tls.RequireAnyClientCert, nil
	case "verify_if_given":
		return tls.VerifyClientCertIfGiven, nil
	case "require_and_verify":
		return tls.RequireAndVerifyClientCert, nil
	default:
		return tls.NoClientCert, fmt.Errorf("invalid tls.client_auth_mode %q (allowed: none, request, require_any, verify_if_given, require_and_verify)", mode)
	}
}

func modeRequiresClientCA(mode string) bool {
	return mode == "verify_if_given" || mode == "require_and_verify"
}

func applyEnvOverrides(cfg *Config) error {
	if v, ok := os.LookupEnv("DEV_AGENT_HTTP_BIND_ADDRESS"); ok {
		cfg.HTTP.BindAddress = strings.TrimSpace(v)
	}

	if v, ok := os.LookupEnv("DEV_AGENT_SYSTEMCTL_COMMAND_TIMEOUT"); ok {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("parse DEV_AGENT_SYSTEMCTL_COMMAND_TIMEOUT: %w", err)
		}
		cfg.Systemctl.CommandTimeout = d
	}

	if v, ok := os.LookupEnv("DEV_AGENT_JOBS_MAX_PER_UNIT_QUEUE"); ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("parse DEV_AGENT_JOBS_MAX_PER_UNIT_QUEUE: %w", err)
		}
		cfg.Jobs.MaxPerUnitQueue = n
	}

	if v, ok := os.LookupEnv("DEV_AGENT_JOBS_MAX_TOTAL_JOBS"); ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("parse DEV_AGENT_JOBS_MAX_TOTAL_JOBS: %w", err)
		}
		cfg.Jobs.MaxTotalJobs = n
	}

	if v, ok := os.LookupEnv("DEV_AGENT_JOBS_RETENTION"); ok {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("parse DEV_AGENT_JOBS_RETENTION: %w", err)
		}
		cfg.Jobs.Retention = d
	}

	if v, ok := os.LookupEnv("DEV_AGENT_LOG_LEVEL"); ok {
		cfg.Log.Level = strings.TrimSpace(v)
	}

	if v, ok := os.LookupEnv("DEV_AGENT_METRICS_ENABLED"); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("parse DEV_AGENT_METRICS_ENABLED: %w", err)
		}
		cfg.Metrics.Enabled = b
	}
	if v, ok := os.LookupEnv("DEV_AGENT_TLS_ENABLED"); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("parse DEV_AGENT_TLS_ENABLED: %w", err)
		}
		cfg.TLS.Enabled = b
	}
	if v, ok := os.LookupEnv("DEV_AGENT_TLS_CERT_FILE"); ok {
		cfg.TLS.CertFile = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("DEV_AGENT_TLS_KEY_FILE"); ok {
		cfg.TLS.KeyFile = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("DEV_AGENT_TLS_CLIENT_CA_FILE"); ok {
		cfg.TLS.ClientCAFile = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("DEV_AGENT_TLS_CLIENT_AUTH_MODE"); ok {
		cfg.TLS.ClientAuthMode = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("DEV_AGENT_FILE_API_ENABLED"); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("parse DEV_AGENT_FILE_API_ENABLED: %w", err)
		}
		cfg.FileAPI.Enabled = b
	}
	if v, ok := os.LookupEnv("DEV_AGENT_FILE_API_ALLOWED_ROOTS"); ok {
		cfg.FileAPI.AllowedRoots = splitCSV(v)
	}
	if v, ok := os.LookupEnv("DEV_AGENT_FILE_API_MAX_FILE_SIZE_BYTES"); ok {
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return fmt.Errorf("parse DEV_AGENT_FILE_API_MAX_FILE_SIZE_BYTES: %w", err)
		}
		cfg.FileAPI.MaxFileSizeBytes = n
	}

	return nil
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		out = append(out, trimmed)
	}
	return out
}
