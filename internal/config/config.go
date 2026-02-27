package config

import (
	"errors"
	"fmt"
	"net"
	"os"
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
	return nil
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

	return nil
}
