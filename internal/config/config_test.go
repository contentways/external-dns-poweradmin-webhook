// Copyright (c) 2026 contentways
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := load(env(map[string]string{
		"POWERADMIN_URL":     "https://dns.example.com/",
		"POWERADMIN_API_KEY": " key \n",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		BaseURL:        "https://dns.example.com",
		APIKey:         "key",
		Timeout:        30 * time.Second,
		DefaultTTL:     60,
		ZoneCacheTTL:   5 * time.Minute,
		WebhookAddress: "127.0.0.1:8888",
		HealthAddress:  ":8080",
		LogLevel:       slog.LevelInfo,
		LogFormat:      "text",
		DryRun:         true,
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("got %+v\nwant %+v", cfg, want)
	}
}

func TestLoadAll(t *testing.T) {
	cfg, err := load(env(map[string]string{
		"POWERADMIN_URL":                  "http://pa.dns.svc:8080",
		"POWERADMIN_API_KEY":              "key",
		"POWERADMIN_CA_BUNDLE_FILE":       "/etc/ca/ca.crt",
		"POWERADMIN_INSECURE_SKIP_VERIFY": "true",
		"POWERADMIN_TIMEOUT":              "5s",
		"DOMAIN_FILTER":                   "Example.com., example.org,,",
		"EXCLUDE_DOMAIN_FILTER":           "internal.example.com",
		"DEFAULT_TTL":                     "60",
		"ZONE_CACHE_TTL":                  "1m",
		"DRY_RUN":                         "1",
		"WEBHOOK_ADDRESS":                 "127.0.0.1:9999",
		"HEALTH_ADDRESS":                  ":9090",
		"LOG_LEVEL":                       "debug",
		"LOG_FORMAT":                      "JSON",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg.DomainFilter, []string{"example.com", "example.org"}) {
		t.Errorf("DomainFilter = %q", cfg.DomainFilter)
	}
	if !reflect.DeepEqual(cfg.ExcludeDomains, []string{"internal.example.com"}) {
		t.Errorf("ExcludeDomains = %q", cfg.ExcludeDomains)
	}
	if !cfg.InsecureSkipVerify || !cfg.DryRun || cfg.Timeout != 5*time.Second || cfg.DefaultTTL != 60 ||
		cfg.ZoneCacheTTL != time.Minute || cfg.LogLevel != slog.LevelDebug || cfg.LogFormat != "json" ||
		cfg.WebhookAddress != "127.0.0.1:9999" || cfg.HealthAddress != ":9090" || cfg.CABundleFile != "/etc/ca/ca.crt" {
		t.Errorf("unexpected config %+v", cfg)
	}
}

func TestLoadErrors(t *testing.T) {
	_, err := load(env(map[string]string{
		"POWERADMIN_URL":     "dns.example.com",
		"DEFAULT_TTL":        "0",
		"DRY_RUN":            "maybe",
		"POWERADMIN_TIMEOUT": "-1s",
		"LOG_LEVEL":          "loud",
		"LOG_FORMAT":         "xml",
	}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{
		"POWERADMIN_URL", "POWERADMIN_API_KEY", "DEFAULT_TTL", "DRY_RUN", "POWERADMIN_TIMEOUT", "LOG_LEVEL", "LOG_FORMAT",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s: %v", want, err)
		}
	}
}
