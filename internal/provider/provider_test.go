// Copyright (c) 2026 contentways
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/contentways/poweradmin-go/v5/poweradmin"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/plan"

	"github.com/contentways/external-dns-poweradmin-webhook/internal/fakeapi"
)

func newProvider(t *testing.T, f *fakeapi.API, opts Options) *Provider {
	t.Helper()
	client, err := poweradmin.NewClient(poweradmin.WithBaseURL(f.URL), poweradmin.WithAPIKey(fakeapi.APIKey))
	if err != nil {
		t.Fatal(err)
	}
	if opts.DefaultTTL == 0 {
		opts.DefaultTTL = 300
	}
	if opts.ZoneCacheTTL == 0 {
		opts.ZoneCacheTTL = time.Minute
	}
	opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(client, opts)
}

func rec(content string) fakeapi.Record { return fakeapi.Record{Content: content} }

// byKey indexes endpoints by "name type".
func byKey(eps []*endpoint.Endpoint) map[string]*endpoint.Endpoint {
	m := map[string]*endpoint.Endpoint{}
	for _, ep := range eps {
		m[ep.DNSName+" "+ep.RecordType] = ep
	}
	return m
}

func targets(ep *endpoint.Endpoint) []string {
	t := slices.Clone([]string(ep.Targets))
	slices.Sort(t)
	return t
}

func TestRecords(t *testing.T) {
	for _, quoted := range []bool{false, true} {
		f := fakeapi.New(t, "example.com", "example.org")
		f.QuoteTXT = quoted
		f.Seed(1, fakeapi.RRSet{Name: "example.com", Type: "SOA", TTL: 3600, Records: []fakeapi.Record{rec("ns1.example.com. hostmaster.example.com. 1 2 3 4 5")}})
		f.Seed(1, fakeapi.RRSet{Name: "example.com", Type: "NS", TTL: 3600, Records: []fakeapi.Record{rec("ns1.example.com"), rec("ns2.example.com")}})
		f.Seed(1, fakeapi.RRSet{Name: "www.example.com", Type: "A", TTL: 60, Records: []fakeapi.Record{rec("192.0.2.1"), {Content: "192.0.2.9", Disabled: true}, rec("192.0.2.2")}})
		f.Seed(1, fakeapi.RRSet{Name: "off.example.com", Type: "A", TTL: 60, Records: []fakeapi.Record{{Content: "192.0.2.3", Disabled: true}}})
		f.Seed(1, fakeapi.RRSet{Name: "app.example.com", Type: "CNAME", TTL: 300, Records: []fakeapi.Record{rec("Lb.Example.net")}})
		f.Seed(1, fakeapi.RRSet{Name: "example.com", Type: "MX", TTL: 300, Records: []fakeapi.Record{{Content: "mx1.example.com", Priority: 10}, {Content: "mx2.example.com", Priority: 20}}})
		f.Seed(1, fakeapi.RRSet{Name: "_sip._tcp.example.com", Type: "SRV", TTL: 300, Records: []fakeapi.Record{{Content: "5 5060 sip.example.com", Priority: 10}}})
		f.Seed(1, fakeapi.RRSet{Name: "example.com", Type: "TXT", TTL: 300, Records: []fakeapi.Record{rec("heritage=external-dns,external-dns/owner=test")}})
		f.Seed(1, fakeapi.RRSet{Name: "example.com", Type: "CAA", TTL: 300, Records: []fakeapi.Record{rec(`0 issue "letsencrypt.org"`)}})
		f.Seed(2, fakeapi.RRSet{Name: "example.org", Type: "AAAA", TTL: 120, Records: []fakeapi.Record{rec("2001:db8::1")}})

		eps, err := newProvider(t, f, Options{}).Records(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		got := byKey(eps)
		want := map[string][]string{
			"example.com NS":            {"ns1.example.com", "ns2.example.com"},
			"www.example.com A":         {"192.0.2.1", "192.0.2.2"},
			"app.example.com CNAME":     {"lb.example.net"},
			"example.com MX":            {"10 mx1.example.com", "20 mx2.example.com"},
			"_sip._tcp.example.com SRV": {"10 5 5060 sip.example.com"},
			"example.com TXT":           {`"heritage=external-dns,external-dns/owner=test"`},
			"example.org AAAA":          {"2001:db8::1"},
		}
		if len(got) != len(want) {
			t.Errorf("quoted=%v: got endpoints %v", quoted, eps)
		}
		for key, w := range want {
			ep, ok := got[key]
			if !ok {
				t.Errorf("quoted=%v: missing %s", quoted, key)
				continue
			}
			if !reflect.DeepEqual(targets(ep), w) {
				t.Errorf("quoted=%v: %s targets = %q, want %q", quoted, key, targets(ep), w)
			}
		}
		if ttl := got["www.example.com A"].RecordTTL; ttl != 60 {
			t.Errorf("TTL = %d, want 60", ttl)
		}
	}
}

func TestRecordsDomainFilter(t *testing.T) {
	f := fakeapi.New(t, "example.com", "example.org")
	f.Seed(1, fakeapi.RRSet{Name: "a.example.com", Type: "A", TTL: 60, Records: []fakeapi.Record{rec("192.0.2.1")}})
	f.Seed(1, fakeapi.RRSet{Name: "a.internal.example.com", Type: "A", TTL: 60, Records: []fakeapi.Record{rec("192.0.2.2")}})
	f.Seed(2, fakeapi.RRSet{Name: "a.example.org", Type: "A", TTL: 60, Records: []fakeapi.Record{rec("192.0.2.3")}})

	p := newProvider(t, f, Options{DomainFilter: []string{"example.com"}, ExcludeDomains: []string{"internal.example.com"}})
	eps, err := p.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(eps) != 1 || eps[0].DNSName != "a.example.com" {
		t.Errorf("got %v, want only a.example.com", eps)
	}
	if f.CallCount("GET rrsets") != 1 {
		t.Errorf("listed %d zones' records, want only example.com", f.CallCount("GET rrsets"))
	}
	if df := p.GetDomainFilter(); !reflect.DeepEqual(df.(*endpoint.DomainFilter).Filters, []string{"example.com"}) {
		t.Errorf("domain filter = %v", df)
	}
}

func TestSubdomainFilter(t *testing.T) {
	f := fakeapi.New(t, "example.com", "example.org")
	f.Seed(1, fakeapi.RRSet{Name: "a.example.com", Type: "A", TTL: 60, Records: []fakeapi.Record{rec("192.0.2.1")}})
	f.Seed(1, fakeapi.RRSet{Name: "a.sub.example.com", Type: "A", TTL: 60, Records: []fakeapi.Record{rec("192.0.2.2")}})

	p := newProvider(t, f, Options{DomainFilter: []string{"sub.example.com"}})
	eps, err := p.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(eps) != 1 || eps[0].DNSName != "a.sub.example.com" {
		t.Errorf("got %v, want only a.sub.example.com", eps)
	}
	if f.CallCount("GET rrsets") != 1 {
		t.Errorf("listed %d zones' records, want only example.com", f.CallCount("GET rrsets"))
	}

	err = p.ApplyChanges(context.Background(), &plan.Changes{Create: []*endpoint.Endpoint{
		endpoint.NewEndpointWithTTL("b.sub.example.com", "A", 60, "192.0.2.3"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Get(1, "b.sub.example.com", "A"); !ok {
		t.Error("b.sub.example.com was not created in example.com")
	}

	err = p.ApplyChanges(context.Background(), &plan.Changes{Delete: []*endpoint.Endpoint{
		endpoint.NewEndpointWithTTL("a.example.com", "A", 60, "192.0.2.1"),
	}})
	if err == nil || !strings.Contains(err.Error(), "outside the domain filter") {
		t.Errorf("err = %v, want a domain filter error", err)
	}
	if _, ok := f.Get(1, "a.example.com", "A"); !ok {
		t.Error("a.example.com outside the filter was deleted")
	}
}

func TestGetDomainFilterFromZones(t *testing.T) {
	f := fakeapi.New(t, "example.org", "example.com")
	df := newProvider(t, f, Options{ExcludeDomains: []string{"internal.example.com"}}).GetDomainFilter().(*endpoint.DomainFilter)
	if !reflect.DeepEqual(df.Filters, []string{"example.com", "example.org"}) {
		t.Errorf("filters = %q", df.Filters)
	}
	if df.Match("x.internal.example.com") || !df.Match("x.example.com") {
		t.Error("exclusions are not applied")
	}
}

func TestZoneCache(t *testing.T) {
	f := fakeapi.New(t, "example.com")
	p := newProvider(t, f, Options{ZoneCacheTTL: time.Minute})
	now := time.Now()
	p.now = func() time.Time { return now }
	for range 3 {
		if _, err := p.Records(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.CallCount("GET zones"); n != 1 {
		t.Errorf("zones listed %d times, want 1", n)
	}
	now = now.Add(2 * time.Minute)
	if _, err := p.Records(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := f.CallCount("GET zones"); n != 2 {
		t.Errorf("zones listed %d times after expiry, want 2", n)
	}
}

func TestRecordsErrors(t *testing.T) {
	f := fakeapi.New(t, "example.com")
	f.Status = http.StatusForbidden
	_, err := newProvider(t, f, Options{}).Records(context.Background())
	if err == nil || !strings.Contains(err.Error(), "API key was rejected") {
		t.Errorf("err = %v", err)
	}

	f = fakeapi.New(t, "example.com")
	p := newProvider(t, f, Options{})
	if err := p.Ready(context.Background()); err != nil {
		t.Errorf("Ready: %v", err)
	}
	f.Status = http.StatusInternalServerError
	if err := p.Ready(context.Background()); err == nil {
		t.Error("Ready succeeded during an outage")
	}
}

func TestAdjustEndpoints(t *testing.T) {
	in := []*endpoint.Endpoint{
		endpoint.NewEndpoint("WWW.Example.com.", "CNAME", "LB.example.net."),
		endpoint.NewEndpoint("example.com", "TXT", "v=spf1 -all"),
		endpoint.NewEndpoint("example.com", "TXT", `"already quoted"`),
		endpoint.NewEndpoint("example.com", "MX", "10 MX.example.com."),
		endpoint.NewEndpoint("_sip._tcp.example.com", "SRV", "10  5 5060 sip.example.com."),
		endpoint.NewEndpoint("example.com", "A", "192.0.2.1"),
	}
	out, err := newProvider(t, fakeapi.New(t), Options{}).AdjustEndpoints(in)
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]string{
		{"www.example.com", "lb.example.net"},
		{"example.com", `"v=spf1 -all"`},
		{"example.com", `"already quoted"`},
		{"example.com", "10 mx.example.com"},
		{"_sip._tcp.example.com", "10 5 5060 sip.example.com"},
		{"example.com", "192.0.2.1"},
	}
	for i, ep := range out {
		if ep.DNSName != want[i][0] || ep.Targets[0] != want[i][1] {
			t.Errorf("%d: got %s %q, want %s %q", i, ep.DNSName, ep.Targets[0], want[i][0], want[i][1])
		}
	}
}

func TestApplyChanges(t *testing.T) {
	f := fakeapi.New(t, "example.com", "sub.example.com")
	f.QuoteTXT = true
	f.Seed(1, fakeapi.RRSet{Name: "old.example.com", Type: "A", TTL: 60, Records: []fakeapi.Record{rec("192.0.2.1")}})
	f.Seed(1, fakeapi.RRSet{Name: "keep.example.com", Type: "A", TTL: 60, Records: []fakeapi.Record{rec("192.0.2.1"), {Content: "192.0.2.99", Disabled: true}}})
	f.Seed(1, fakeapi.RRSet{Name: "upd.example.com", Type: "A", TTL: 120, Records: []fakeapi.Record{rec("192.0.2.1"), {Content: "192.0.2.98", Disabled: true}}})
	p := newProvider(t, f, Options{DefaultTTL: 300})

	changes := &plan.Changes{
		Create: []*endpoint.Endpoint{
			endpoint.NewEndpoint("new.example.com", "A", "192.0.2.10", "192.0.2.11"),
			endpoint.NewEndpointWithTTL("app.sub.example.com", "CNAME", 30, "lb.example.net"),
			endpoint.NewEndpoint("a-new.example.com", "TXT", `"heritage=external-dns,external-dns/owner=test"`),
			endpoint.NewEndpoint("example.com", "MX", "10 mx1.example.com", "20 mx2.example.com"),
			endpoint.NewEndpoint("_sip._tcp.example.com", "SRV", "10 5 5060 sip.example.com"),
		},
		UpdateOld: []*endpoint.Endpoint{endpoint.NewEndpoint("upd.example.com", "A", "192.0.2.1")},
		UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpoint("upd.example.com", "A", "192.0.2.2")},
		Delete: []*endpoint.Endpoint{
			endpoint.NewEndpoint("old.example.com", "A", "192.0.2.1"),
			endpoint.NewEndpoint("keep.example.com", "A", "192.0.2.1"),
			endpoint.NewEndpoint("gone.example.com", "A", "192.0.2.1"),
		},
	}
	if err := p.ApplyChanges(context.Background(), changes); err != nil {
		t.Fatal(err)
	}

	check := func(zoneID int, name, typ string, ttl int, want ...fakeapi.Record) {
		t.Helper()
		rr, ok := f.Get(zoneID, name, typ)
		if !ok {
			t.Errorf("%s %s missing", name, typ)
			return
		}
		if rr.TTL != ttl {
			t.Errorf("%s %s TTL = %d, want %d", name, typ, rr.TTL, ttl)
		}
		got := slices.Clone(rr.Records)
		slices.SortFunc(got, func(a, b fakeapi.Record) int { return strings.Compare(a.Content, b.Content) })
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s %s records = %+v, want %+v", name, typ, got, want)
		}
	}
	check(1, "new.example.com", "A", 300, rec("192.0.2.10"), rec("192.0.2.11"))
	check(2, "app.sub.example.com", "CNAME", 30, rec("lb.example.net"))
	check(1, "a-new.example.com", "TXT", 300, rec("heritage=external-dns,external-dns/owner=test"))
	check(1, "example.com", "MX", 300, fakeapi.Record{Content: "mx1.example.com", Priority: 10}, fakeapi.Record{Content: "mx2.example.com", Priority: 20})
	check(1, "_sip._tcp.example.com", "SRV", 300, fakeapi.Record{Content: "5 5060 sip.example.com", Priority: 10})
	check(1, "upd.example.com", "A", 120, rec("192.0.2.2"), fakeapi.Record{Content: "192.0.2.98", Disabled: true})
	check(1, "keep.example.com", "A", 60, fakeapi.Record{Content: "192.0.2.99", Disabled: true})
	if _, ok := f.Get(1, "old.example.com", "A"); ok {
		t.Error("old.example.com was not deleted")
	}
	if _, ok := f.Get(1, "app.sub.example.com", "CNAME"); ok {
		t.Error("app.sub.example.com was written to the parent zone")
	}

	// What was written reads back as what ExternalDNS asked for.
	eps, err := p.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := byKey(eps)
	for _, ep := range changes.Create {
		if g, ok := got[ep.DNSName+" "+ep.RecordType]; !ok || !g.Targets.Same(ep.Targets) {
			t.Errorf("%s %s reads back as %v", ep.DNSName, ep.RecordType, g)
		}
	}
}

func TestApplyChangesErrors(t *testing.T) {
	f := fakeapi.New(t, "example.com")
	p := newProvider(t, f, Options{})
	withID := endpoint.NewEndpoint("w.example.com", "A", "192.0.2.1")
	withID.SetIdentifier = "eu"

	err := p.ApplyChanges(context.Background(), &plan.Changes{Create: []*endpoint.Endpoint{
		endpoint.NewEndpoint("bad.example.com", "MX", "mx.example.com"),
		endpoint.NewEndpoint("bad2.example.com", "SRV", "10 5 99999 sip.example.com"),
		endpoint.NewEndpoint("x.example.net", "A", "192.0.2.1"),
		endpoint.NewEndpoint("naptr.example.com", "NAPTR", "100 10 \"u\" \"E2U+sip\" \"!^.*$!sip:x@example.com!\" ."),
		withID,
		endpoint.NewEndpoint("ok.example.com", "A", "192.0.2.1"),
	}})
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"bad.example.com MX", "bad2.example.com SRV", "x.example.net A: no managed", "NAPTR: record type", "set identifiers"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %q: %v", want, err)
		}
	}
	if _, ok := f.Get(1, "ok.example.com", "A"); !ok {
		t.Error("a valid change was not applied because of the invalid ones")
	}

	f.Status = http.StatusInternalServerError
	p = newProvider(t, f, Options{})
	if err := p.ApplyChanges(context.Background(), &plan.Changes{Create: []*endpoint.Endpoint{endpoint.NewEndpoint("y.example.com", "A", "192.0.2.1")}}); err == nil {
		t.Error("expected an error during an outage")
	}
}

func TestApplyChangesDryRun(t *testing.T) {
	f := fakeapi.New(t, "example.com")
	f.Seed(1, fakeapi.RRSet{Name: "old.example.com", Type: "A", TTL: 60, Records: []fakeapi.Record{rec("192.0.2.1")}})
	p := newProvider(t, f, Options{DryRun: true})
	err := p.ApplyChanges(context.Background(), &plan.Changes{
		Create: []*endpoint.Endpoint{endpoint.NewEndpoint("new.example.com", "A", "192.0.2.1")},
		Delete: []*endpoint.Endpoint{endpoint.NewEndpoint("old.example.com", "A", "192.0.2.1")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if f.CallCount("PUT rrsets") != 0 || f.CallCount("DELETE rrsets/item") != 0 || f.Count(1) != 1 {
		t.Error("dry run changed records")
	}
}

func TestStalePlan(t *testing.T) {
	f := fakeapi.New(t, "example.com")
	name := "old.example.com"
	f.Seed(1, fakeapi.RRSet{Name: name, Type: "A", TTL: 60, Records: []fakeapi.Record{rec("192.0.2.1")}})
	p := newProvider(t, f, Options{DefaultTTL: 60})
	stale := []*endpoint.Endpoint{endpoint.NewEndpoint(name, "A", "192.0.2.2")}
	for _, changes := range []*plan.Changes{{Delete: stale}, {Create: stale}, {UpdateOld: stale, UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpoint(name, "A", "192.0.2.3")}}, {UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpoint(name, "A")}}} {
		if err := p.ApplyChanges(t.Context(), changes); err == nil {
			t.Error("accepted unsafe plan")
		}
		rr, ok := f.Get(1, name, "A")
		if !ok || len(rr.Records) != 1 || rr.Records[0].Content != "192.0.2.1" {
			t.Fatal("changed live record")
		}
	}
}
