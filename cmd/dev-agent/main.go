package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"dev-agent/internal/api"
	"dev-agent/internal/config"
	"dev-agent/internal/files"
	"dev-agent/internal/jobs"
	"dev-agent/internal/observability"
	"dev-agent/internal/systemctl"

	"github.com/prometheus/client_golang/prometheus"
)

type actionRunner struct {
	client *systemctl.Client
}

func (r actionRunner) Run(ctx context.Context, action jobs.Action, unit string) (jobs.RunResult, error) {
	result, err := r.client.ExecuteAction(ctx, string(action), unit)
	return jobs.RunResult{
		ExitCode: result.ExitCode,
		Stdout:   result.Stdout,
		Stderr:   result.Stderr,
	}, err
}

func main() {
	configPath := flag.String("config", "", "Path to dev-agent YAML config file")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		slog.Error("failed to load config", "error", err)
		os.Exit(1)
	}
	logger := observability.NewLogger(cfg.Log.Level)

	if os.Geteuid() != 0 {
		logger.Error("dev-agent must run as root")
		os.Exit(1)
	}

	registry := prometheus.NewRegistry()
	metrics := observability.NewMetrics(registry)
	client := systemctl.NewClient(systemctl.CommandExecutor{})
	scheduler := jobs.NewScheduler(jobs.Config{
		CommandTimeout:  cfg.Systemctl.CommandTimeout,
		MaxPerUnitQueue: cfg.Jobs.MaxPerUnitQueue,
		MaxTotalJobs:    cfg.Jobs.MaxTotalJobs,
		Retention:       cfg.Jobs.Retention,
		CleanupInterval: time.Minute,
	}, actionRunner{client: client}, metrics)
	defer scheduler.Close()

	var metricsHandler http.Handler
	if cfg.Metrics.Enabled {
		metricsHandler = metrics.Handler()
	}

	var fileService *files.Service
	if cfg.FileAPI.Enabled {
		fileService, err = files.NewService(cfg.FileAPI.AllowedRoots, cfg.FileAPI.MaxFileSizeBytes)
		if err != nil {
			logger.Error("failed to initialize file service", "error", err)
			os.Exit(1)
		}
	}

	handlers := api.NewHandlers(scheduler, client, fileService, logger)
	router := api.NewRouter(handlers, metrics, metricsHandler)

	tlsCfg, err := buildTLSConfig(cfg)
	if err != nil {
		logger.Error("failed to initialize tls config", "error", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              cfg.HTTP.BindAddress,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		TLSConfig:         tlsCfg,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info(
			"starting dev-agent",
			"addr",
			cfg.HTTP.BindAddress,
			"tls_enabled",
			cfg.TLS.Enabled,
			"tls_client_auth_mode",
			cfg.EffectiveClientAuthMode(),
		)
		var err error
		if cfg.TLS.Enabled {
			err = srv.ListenAndServeTLS(cfg.TLS.CertFile, cfg.TLS.KeyFile)
		} else {
			err = srv.ListenAndServe()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	select {
	case sig := <-sigCh:
		logger.Info("shutdown signal received", "signal", sig.String())
	case serveErr := <-errCh:
		if serveErr != nil {
			logger.Error("http server failed", "error", serveErr)
			os.Exit(1)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
		os.Exit(1)
	}
	logger.Info("dev-agent stopped")
}

func buildTLSConfig(cfg config.Config) (*tls.Config, error) {
	if !cfg.TLS.Enabled {
		return nil, nil
	}

	clientAuth, err := cfg.TLSClientAuthType()
	if err != nil {
		return nil, err
	}

	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		ClientAuth: clientAuth,
	}
	if cfg.TLS.ClientCAFile == "" {
		return tlsCfg, nil
	}

	caBytes, err := os.ReadFile(cfg.TLS.ClientCAFile)
	if err != nil {
		return nil, fmt.Errorf("read tls.client_ca_file: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caBytes) {
		return nil, errors.New("parse tls.client_ca_file: no valid certificates found")
	}
	tlsCfg.ClientCAs = pool
	return tlsCfg, nil
}
