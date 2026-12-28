// Copyright (c) 2026 contentways
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/contentways/poweradmin-go/v5/poweradmin"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/pkg/apis/externaldns"
	"sigs.k8s.io/external-dns/plan"
	"sigs.k8s.io/external-dns/provider/webhook"

	"github.com/contentways/external-dns-poweradmin-webhook/internal/fakeapi"
	"github.com/contentways/external-dns-poweradmin-webhook/internal/provider"
)

func newTestProvider(t *testing.T, f *fakeapi.API) *provider.Provider {
	t.Helper()
	client, err := poweradmin.NewClient(poweradmin.WithBaseURL(f.URL), poweradmin.WithAPIKey(fakeapi.APIKey))
	if err != nil {
		t.Fatal(err)
	}
	return provider.New(client, provider.Options{
		DefaultTTL:   300,
		ZoneCacheTTL: time.Minute,
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

// TestWebhookProtocol drives the webhook with the client ExternalDNS itself
// uses for --provider=webhook.
func TestWebhookProtocol(t *testing.T) {
	f := fakeapi.New(t, "example.com")
	f.Seed(1, fakeapi.RRSet{Name: "www.example.com", Type: "A", TTL: 60, Records: []fakeapi.Record{{Content: "192.0.2.1"}}})
	srv := httptest.NewServer(webhookHandler(newTestProvider(t, f)))
	t.Cleanup(srv.Close)

	ctx := context.Background()
	client, err := webhook.New(ctx, &externaldns.Config{
		WebhookProviderURL:          srv.URL,
		WebhookProviderReadTimeout:  5 * time.Second,
		WebhookProviderWriteTimeout: 10 * time.Second,
	}, nil)
	if err != nil {
		t.Fatalf("negotiation failed: %v", err)
	}
	if df, ok := client.GetDomainFilter().(*endpoint.DomainFilter); !ok || !df.Match("www.example.com") || df.Match("example.net") {
		t.Errorf("negotiated domain filter = %#v", client.GetDomainFilter())
	}

	eps, err := client.Records(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(eps) != 1 || eps[0].DNSName != "www.example.com" || eps[0].Targets[0] != "192.0.2.1" {
		t.Errorf("records = %v", eps)
	}

	adjusted, err := client.AdjustEndpoints([]*endpoint.Endpoint{endpoint.NewEndpoint("App.example.com.", "CNAME", "lb.example.net.")})
	if err != nil {
		t.Fatal(err)
	}
	if adjusted[0].DNSName != "app.example.com" || adjusted[0].Targets[0] != "lb.example.net" {
		t.Errorf("adjusted = %v", adjusted)
	}

	err = client.ApplyChanges(ctx, &plan.Changes{
		Create:    []*endpoint.Endpoint{endpoint.NewEndpoint("app.example.com", "CNAME", "lb.example.net")},
		UpdateOld: []*endpoint.Endpoint{endpoint.NewEndpoint("www.example.com", "A", "192.0.2.1")},
		UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpoint("www.example.com", "A", "192.0.2.2")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rr, ok := f.Get(1, "app.example.com", "CNAME"); !ok || rr.Records[0].Content != "lb.example.net" {
		t.Errorf("CNAME = %+v", rr)
	}
	if rr, _ := f.Get(1, "www.example.com", "A"); rr.Records[0].Content != "192.0.2.2" {
		t.Errorf("A = %+v", rr)
	}

	// A failed change is reported to ExternalDNS, so it retries.
	err = client.ApplyChanges(ctx, &plan.Changes{Create: []*endpoint.Endpoint{endpoint.NewEndpoint("x.example.net", "A", "192.0.2.1")}})
	if err == nil {
		t.Error("expected ApplyChanges to fail for a name outside the zones")
	}
}

func TestHealth(t *testing.T) {
	f := fakeapi.New(t, "example.com")
	srv := httptest.NewServer(healthHandler(newTestProvider(t, f)))
	t.Cleanup(srv.Close)

	status := func(path string) int {
		t.Helper()
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if s := status("/healthz"); s != http.StatusOK {
		t.Errorf("/healthz = %d", s)
	}
	if s := status("/readyz"); s != http.StatusOK {
		t.Errorf("/readyz = %d", s)
	}
	f.Status = http.StatusUnauthorized
	if s := status("/readyz"); s != http.StatusServiceUnavailable {
		t.Errorf("/readyz with a rejected key = %d", s)
	}
	if s := status("/healthz"); s != http.StatusOK {
		t.Errorf("/healthz with a rejected key = %d", s)
	}
}

func TestMetricsEndpoint(t *testing.T) {
	f := fakeapi.New(t, "example.com")
	w := httptest.NewRecorder()
	healthHandler(newTestProvider(t, f)).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusOK || w.Body.Len() == 0 {
		t.Fatalf("metrics status %d", w.Code)
	}
}
