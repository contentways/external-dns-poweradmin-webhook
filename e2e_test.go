// Copyright (c) 2026 contentways
// SPDX-License-Identifier: Apache-2.0

//go:build e2e

package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/contentways/poweradmin-go/v4/poweradmin"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/plan"

	"github.com/contentways/external-dns-poweradmin-webhook/internal/provider"
)

// TestEndToEnd runs the provider against Poweradmin and PowerDNS started by
// hack/e2e/up.sh (make test-e2e) and checks the answers PowerDNS gives.
func TestEndToEnd(t *testing.T) {
	baseURL, apiKey := os.Getenv("POWERADMIN_URL"), os.Getenv("POWERADMIN_API_KEY")
	zone, dnsServer := os.Getenv("POWERADMIN_ZONE"), os.Getenv("POWERADMIN_DNS_SERVER")
	if baseURL == "" || apiKey == "" || zone == "" || dnsServer == "" {
		t.Skip("POWERADMIN_URL, POWERADMIN_API_KEY, POWERADMIN_ZONE and POWERADMIN_DNS_SERVER are not set")
	}
	client, err := poweradmin.NewClient(poweradmin.WithBaseURL(baseURL), poweradmin.WithAPIKey(apiKey))
	if err != nil {
		t.Fatal(err)
	}
	p := provider.New(client, provider.Options{
		DefaultTTL:   300,
		ZoneCacheTTL: time.Minute,
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, dnsServer)
		},
	}
	ctx := context.Background()
	name := func(label string) string { return label + "." + zone }

	desired := []*endpoint.Endpoint{
		endpoint.NewEndpointWithTTL(name("www"), "A", 60, "192.0.2.1", "192.0.2.2"),
		endpoint.NewEndpoint(name("www"), "AAAA", "2001:db8::1"),
		endpoint.NewEndpoint(name("app"), "CNAME", name("www")+"."),
		endpoint.NewEndpoint(name("a-www"), "TXT", `"heritage=external-dns,external-dns/owner=e2e,external-dns/resource=service/default/www"`),
		endpoint.NewEndpoint(name("spf"), "TXT", "v=spf1 include:example.net -all"),
		endpoint.NewEndpoint(zone, "MX", "10 mx1."+zone, "20 mx2."+zone),
		endpoint.NewEndpoint("_sip._tcp."+zone, "SRV", "10 5 5060 "+name("www")),
		endpoint.NewEndpoint(name("sub"), "NS", "ns1.example.net", "ns2.example.net"),
	}
	if _, err := p.AdjustEndpoints(desired); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = p.ApplyChanges(ctx, &plan.Changes{Delete: desired})
	})

	if err := p.ApplyChanges(ctx, &plan.Changes{Create: desired}); err != nil {
		t.Fatalf("create: %v", err)
	}
	assertRecords(t, p, desired)

	if addrs, err := resolver.LookupHost(ctx, name("www")); err != nil || !sameSet(addrs, []string{"192.0.2.1", "192.0.2.2", "2001:db8::1"}) {
		t.Errorf("www = %v, %v", addrs, err)
	}
	if cname, err := resolver.LookupCNAME(ctx, name("app")); err != nil || cname != name("www")+"." {
		t.Errorf("app CNAME = %q, %v", cname, err)
	}
	if txt, err := resolver.LookupTXT(ctx, name("spf")); err != nil || !sameSet(txt, []string{"v=spf1 include:example.net -all"}) {
		t.Errorf("spf TXT = %q, %v", txt, err)
	}
	if txt, err := resolver.LookupTXT(ctx, name("a-www")); err != nil || len(txt) != 1 || !strings.HasPrefix(txt[0], "heritage=external-dns,") {
		t.Errorf("registry TXT = %q, %v", txt, err)
	}
	if mx, err := resolver.LookupMX(ctx, zone); err != nil || len(mx) != 2 || mx[0].Pref != 10 || mx[0].Host != "mx1."+zone+"." {
		t.Errorf("MX = %v, %v", mx, err)
	}
	if _, srv, err := resolver.LookupSRV(ctx, "sip", "tcp", zone); err != nil || len(srv) != 1 ||
		srv[0].Priority != 10 || srv[0].Weight != 5 || srv[0].Port != 5060 || srv[0].Target != name("www")+"." {
		t.Errorf("SRV = %v, %v", srv, err)
	}

	// update: new targets and TTL
	updated := endpoint.NewEndpointWithTTL(name("www"), "A", 120, "192.0.2.3")
	if err := p.ApplyChanges(ctx, &plan.Changes{UpdateOld: desired[:1], UpdateNew: []*endpoint.Endpoint{updated}}); err != nil {
		t.Fatalf("update: %v", err)
	}
	desired[0] = updated
	assertRecords(t, p, desired)
	if addrs, err := resolver.LookupIP(ctx, "ip4", name("www")); err != nil || len(addrs) != 1 || addrs[0].String() != "192.0.2.3" {
		t.Errorf("www after update = %v, %v", addrs, err)
	}

	// the API key only sees the test zone
	err = p.ApplyChanges(ctx, &plan.Changes{Create: []*endpoint.Endpoint{endpoint.NewEndpoint("x.other-"+zone, "A", "192.0.2.1")}})
	if err == nil || !strings.Contains(err.Error(), "no managed Poweradmin zone") {
		t.Errorf("write to a zone outside the API key's scope: %v", err)
	}

	if err := p.ApplyChanges(ctx, &plan.Changes{Delete: desired}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	eps, err := p.Records(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, ep := range eps {
		if ep.DNSName != zone || ep.RecordType != "NS" {
			t.Errorf("left over after delete: %v", ep)
		}
	}
	if _, err := resolver.LookupHost(ctx, name("www")); err == nil {
		t.Error("www still resolves after delete")
	}
}

// assertRecords checks that Records returns every desired endpoint as it was
// asked for, which is what keeps ExternalDNS from planning the same change
// again in its next run.
func assertRecords(t *testing.T, p *provider.Provider, desired []*endpoint.Endpoint) {
	t.Helper()
	eps, err := p.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range desired {
		i := slices.IndexFunc(eps, func(ep *endpoint.Endpoint) bool {
			return ep.DNSName == want.DNSName && ep.RecordType == want.RecordType
		})
		if i < 0 {
			t.Errorf("%s %s missing from Records", want.DNSName, want.RecordType)
			continue
		}
		got := eps[i]
		if !got.Targets.Same(want.Targets) {
			t.Errorf("%s %s targets = %q, want %q", want.DNSName, want.RecordType, got.Targets, want.Targets)
		}
		if want.RecordTTL.IsConfigured() && got.RecordTTL != want.RecordTTL {
			t.Errorf("%s %s TTL = %d, want %d", want.DNSName, want.RecordType, got.RecordTTL, want.RecordTTL)
		}
	}
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}
