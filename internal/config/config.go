// Copyright (c) 2026 contentways
// SPDX-License-Identifier: Apache-2.0

// Package config reads the webhook settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all settings of the webhook.
type Config struct {
	// BaseURL is the Poweradmin URL without /api, e.g. https://dns.example.com.
	BaseURL string
	// APIKey is the Poweradmin API key.
	APIKey string
	// CABundleFile is a PEM file of certificate authorities trusted for
	// BaseURL, for a Poweradmin behind an internal CA.
	CABundleFile string
	// InsecureSkipVerify disables TLS verification. For testing only.
	InsecureSkipVerify bool
	// Timeout of a single Poweradmin request.
	Timeout time.Duration

	// DomainFilter limits the managed zones; empty means every zone the API
	// key may access.
	DomainFilter []string
	// ExcludeDomains are zones or subdomains that are never touched.
	ExcludeDomains []string
	// DefaultTTL applies to endpoints without a TTL.
	DefaultTTL int
	// ZoneCacheTTL is how long the list of zones is reused before it is read
	// again.
	ZoneCacheTTL time.Duration
	// DryRun logs changes instead of applying them.
	DryRun bool

	// WebhookAddress is the listen address of the ExternalDNS webhook API. It
	// is only meant for the ExternalDNS container in the same pod.
	WebhookAddress string
	// HealthAddress is the listen address of /healthz and /readyz.
	HealthAddress string
	LogLevel      slog.Level
	// LogFormat is "text" or "json".
	LogFormat string
}

// FromEnv reads the configuration from the environment.
func FromEnv() (Config, error) {
	return load(os.Getenv)
}

func load(getenv func(string) string) (Config, error) {
	cfg := Config{
		BaseURL:        strings.TrimRight(strings.TrimSpace(getenv("POWERADMIN_URL")), "/"),
		APIKey:         strings.TrimSpace(getenv("POWERADMIN_API_KEY")),
		CABundleFile:   getenv("POWERADMIN_CA_BUNDLE_FILE"),
		DomainFilter:   list(getenv("DOMAIN_FILTER")),
		ExcludeDomains: list(getenv("EXCLUDE_DOMAIN_FILTER")),
		WebhookAddress: orDefault(getenv("WEBHOOK_ADDRESS"), "127.0.0.1:8888"),
		HealthAddress:  orDefault(getenv("HEALTH_ADDRESS"), ":8080"),
		LogFormat:      strings.ToLower(orDefault(getenv("LOG_FORMAT"), "text")),
		Timeout:        30 * time.Second,
		DefaultTTL:     60,
		ZoneCacheTTL:   5 * time.Minute,
		DryRun:         true,
	}

	var errs []error
	if cfg.BaseURL == "" {
		errs = append(errs, errors.New("POWERADMIN_URL is required"))
	} else if u, err := url.Parse(cfg.BaseURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		errs = append(errs, fmt.Errorf("POWERADMIN_URL %q must be an absolute http or https URL", cfg.BaseURL))
	}
	if cfg.APIKey == "" {
		errs = append(errs, errors.New("POWERADMIN_API_KEY is required"))
	}
	if cfg.LogFormat != "text" && cfg.LogFormat != "json" {
		errs = append(errs, fmt.Errorf("LOG_FORMAT must be text or json, got %q", cfg.LogFormat))
	}

	parseBool(getenv, "POWERADMIN_INSECURE_SKIP_VERIFY", &cfg.InsecureSkipVerify, &errs)
	parseBool(getenv, "DRY_RUN", &cfg.DryRun, &errs)
	parseDuration(getenv, "POWERADMIN_TIMEOUT", &cfg.Timeout, &errs)
	parseDuration(getenv, "ZONE_CACHE_TTL", &cfg.ZoneCacheTTL, &errs)

	if v := getenv("DEFAULT_TTL"); v != "" {
		ttl, err := strconv.Atoi(v)
		if err != nil || ttl < 1 {
			errs = append(errs, fmt.Errorf("DEFAULT_TTL must be a positive number of seconds, got %q", v))
		} else {
			cfg.DefaultTTL = ttl
		}
	}
	if v := getenv("LOG_LEVEL"); v != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(v)); err != nil {
			errs = append(errs, fmt.Errorf("LOG_LEVEL must be debug, info, warn or error, got %q", v))
		}
	}

	return cfg, errors.Join(errs...)
}

// list splits a comma-separated list into lower-case names without the
// trailing dot.
func list(v string) []string {
	var out []string
	for item := range strings.SplitSeq(v, ",") {
		item = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(item), "."))
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func parseBool(getenv func(string) string, name string, dst *bool, errs *[]error) {
	v := getenv(name)
	if v == "" {
		return
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s must be true or false, got %q", name, v))
		return
	}
	*dst = b
}

func parseDuration(getenv func(string) string, name string, dst *time.Duration, errs *[]error) {
	v := getenv(name)
	if v == "" {
		return
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		*errs = append(*errs, fmt.Errorf("%s must be a positive duration such as 30s, got %q", name, v))
		return
	}
	*dst = d
}
