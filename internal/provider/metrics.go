// Copyright (c) 2026 contentways
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var operations = prometheus.NewCounterVec(prometheus.CounterOpts{
	Name: "poweradmin_external_dns_operations_total", Help: "Webhook operations by action and outcome.",
}, []string{"action", "result"})

var latency = prometheus.NewHistogramVec(prometheus.HistogramOpts{
	Name: "poweradmin_external_dns_api_request_duration_seconds", Help: "Poweradmin HTTP response latency in seconds.",
}, []string{"method", "code"})

func init() { prometheus.MustRegister(operations, latency) }

// InstrumentTransport records HTTP timings without logging request URLs or payloads.
func InstrumentTransport(rt http.RoundTripper) http.RoundTripper {
	if rt == nil {
		rt = http.DefaultTransport
	}
	return promhttp.InstrumentRoundTripperDuration(latency, rt)
}

func observe(action string, err error, dryRun bool) {
	result := "success"
	if err != nil {
		result = "error"
	} else if dryRun {
		result = "dry_run"
	}
	operations.WithLabelValues(action, result).Inc()
}
