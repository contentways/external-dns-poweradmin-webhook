// Copyright (c) 2026 contentways
// SPDX-License-Identifier: Apache-2.0

// Command webhook is an ExternalDNS webhook provider for Poweradmin.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/contentways/poweradmin-go/v5/poweradmin"
	"golang.org/x/sync/errgroup"
	"sigs.k8s.io/external-dns/provider/webhook/api"

	"github.com/contentways/external-dns-poweradmin-webhook/internal/config"
	"github.com/contentways/external-dns-poweradmin-webhook/internal/provider"
)

// version is set at build time.
var version = "dev"

// maxBodySize caps the change sets ExternalDNS posts.
const maxBodySize = 32 << 20

func main() {
	cfg, err := config.FromEnv()
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid configuration:", err)
		os.Exit(2)
	}
	log := newLogger(cfg)
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, log); err != nil {
		log.Error("webhook stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	httpClient, err := newHTTPClient(cfg)
	if err != nil {
		return err
	}
	httpClient.Transport = provider.InstrumentTransport(httpClient.Transport)
	client, err := poweradmin.NewClient(
		poweradmin.WithBaseURL(cfg.BaseURL),
		poweradmin.WithAPIKey(cfg.APIKey),
		poweradmin.WithHTTPClient(httpClient),
		poweradmin.WithRetry(3),
	)
	if err != nil {
		return fmt.Errorf("creating Poweradmin client: %w", err)
	}
	p := provider.New(client, provider.Options{
		DomainFilter:   cfg.DomainFilter,
		ExcludeDomains: cfg.ExcludeDomains,
		DefaultTTL:     cfg.DefaultTTL,
		ZoneCacheTTL:   cfg.ZoneCacheTTL,
		DryRun:         cfg.DryRun,
		Logger:         log,
	})

	if !cfg.DryRun {
		log.Warn(
			"DNS write operations are enabled",
			"dryRun", false,
			"message", "ExternalDNS --dry-run is not propagated to this Webhook",
		)
	}

	log.Info("starting external-dns-poweradmin-webhook", "version", version, "poweradmin", cfg.BaseURL,
		"domainFilter", cfg.DomainFilter, "excludeDomains", cfg.ExcludeDomains, "dryRun", cfg.DryRun)

	servers := []*http.Server{
		newServer(cfg.WebhookAddress, webhookHandler(p)),
		newServer(cfg.HealthAddress, healthHandler(p)),
	}
	g, ctx := errgroup.WithContext(ctx)
	for _, s := range servers {
		g.Go(func() error {
			log.Info("listening", "address", s.Addr)
			if err := s.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				return fmt.Errorf("serving %s: %w", s.Addr, err)
			}
			return nil
		})
	}
	g.Go(func() error {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var errs []error
		for _, s := range servers {
			errs = append(errs, s.Shutdown(shutdownCtx))
		}
		return errors.Join(errs...)
	})
	return g.Wait()
}

// webhookHandler serves the ExternalDNS webhook API.
func webhookHandler(p *provider.Provider) http.Handler {
	ws := &api.WebhookServer{Provider: p, MaxBodySize: maxBodySize}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", ws.NegotiateHandler)
	mux.HandleFunc(api.UrlRecords, ws.RecordsHandler)
	mux.HandleFunc(api.UrlAdjustEndpoints, ws.AdjustEndpointsHandler)
	return mux
}

// healthHandler serves the probes: /healthz answers while the process runs,
// /readyz only while Poweradmin accepts the API key.
func healthHandler(p *provider.Provider) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := p.Ready(ctx); err != nil {
			slog.Warn("readiness check failed", "error", err)
			http.Error(w, "poweradmin not reachable: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})
	return mux
}

func newServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       time.Minute,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
}

func newHTTPClient(cfg config.Config) (*http.Client, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CABundleFile != "" {
		pem, err := os.ReadFile(cfg.CABundleFile)
		if err != nil {
			return nil, fmt.Errorf("reading POWERADMIN_CA_BUNDLE_FILE: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("POWERADMIN_CA_BUNDLE_FILE %s contains no PEM certificate", cfg.CABundleFile)
		}
		tlsConfig.RootCAs = pool
	}
	if cfg.InsecureSkipVerify {
		tlsConfig.InsecureSkipVerify = true //nolint:gosec // explicitly requested by POWERADMIN_INSECURE_SKIP_VERIFY
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig
	return &http.Client{Timeout: cfg.Timeout, Transport: transport}, nil
}

func newLogger(cfg config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}
	if cfg.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}
