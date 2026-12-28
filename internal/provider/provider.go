// Copyright (c) 2026 contentways
// SPDX-License-Identifier: Apache-2.0

// Package provider implements an ExternalDNS provider on top of the Poweradmin
// API v2. Records are read and written as RRsets, addressed by name and type,
// because record IDs are not stable when Poweradmin runs on the PowerDNS API
// backend.
package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/contentways/poweradmin-go/v5/poweradmin"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/plan"
	"sigs.k8s.io/external-dns/provider"
)

// Options configure a Provider.
type Options struct {
	// DomainFilter limits the managed zones; empty means all zones.
	DomainFilter []string
	// ExcludeDomains are zones or subdomains that are never touched.
	ExcludeDomains []string
	// DefaultTTL applies to endpoints without a TTL.
	DefaultTTL int
	// ZoneCacheTTL is how long the zone list is reused.
	ZoneCacheTTL time.Duration
	// DryRun logs changes instead of applying them.
	DryRun bool
	Logger *slog.Logger
}

// Provider is the Poweradmin ExternalDNS provider.
type Provider struct {
	client *poweradmin.Client
	filter *endpoint.DomainFilter
	opts   Options
	log    *slog.Logger
	now    func() time.Time

	writeMu    sync.Mutex
	mu         sync.Mutex
	zones      []zone
	zonesUntil time.Time
}

var _ provider.Provider = (*Provider)(nil)

type zone struct {
	id   int
	name string
}

// New returns a provider that talks to Poweradmin through client.
func New(client *poweradmin.Client, opts Options) *Provider {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Provider{
		client: client,
		filter: endpoint.NewDomainFilterWithExclusions(opts.DomainFilter, opts.ExcludeDomains),
		opts:   opts,
		log:    opts.Logger,
		now:    time.Now,
	}
}

// GetDomainFilter returns the domains ExternalDNS should manage: the
// configured domains, or the zones the API key may access when none are set.
// Exclusions apply either way.
func (p *Provider) GetDomainFilter() endpoint.DomainFilterInterface {
	if len(p.filter.Filters) > 0 {
		return p.filter
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	zones, err := p.managedZones(ctx)
	if err != nil {
		p.log.Error("listing zones for the domain filter", "error", err)
		return p.filter
	}
	names := make([]string, len(zones))
	for i, z := range zones {
		names[i] = z.name
	}
	return endpoint.NewDomainFilterWithExclusions(names, p.opts.ExcludeDomains)
}

// Ready reports whether Poweradmin answers with the configured API key.
func (p *Provider) Ready(ctx context.Context) error {
	_, _, err := p.client.Zone.List(ctx, poweradmin.ListOpts{Page: 1, PerPage: 1})
	return err
}

// Records returns all supported records of the managed zones.
func (p *Provider) Records(ctx context.Context) ([]*endpoint.Endpoint, error) {
	zones, err := p.managedZones(ctx)
	if err != nil {
		return nil, err
	}
	var endpoints []*endpoint.Endpoint
	for _, z := range zones {
		rrsets, _, err := p.client.RRSet.List(ctx, z.id)
		if err != nil {
			return nil, fmt.Errorf("listing records of zone %s: %w", z.name, err)
		}
		for _, rr := range rrsets {
			ep := toEndpoint(z.name, rr)
			if ep == nil || !p.filter.Match(ep.DNSName) {
				continue
			}
			endpoints = append(endpoints, ep)
		}
	}
	p.log.Debug("read records", "zones", len(zones), "endpoints", len(endpoints))
	return endpoints, nil
}

// AdjustEndpoints brings the desired endpoints into the form Records returns,
// so the plan does not see differences that only lie in the notation, such as
// a trailing dot or TXT quotes.
func (p *Provider) AdjustEndpoints(endpoints []*endpoint.Endpoint) ([]*endpoint.Endpoint, error) {
	for _, ep := range endpoints {
		ep.DNSName = normalize(ep.DNSName)
		for i, t := range ep.Targets {
			ep.Targets[i] = canonicalTarget(ep.RecordType, t)
		}
	}
	return endpoints, nil
}

// ApplyChanges writes the changes RRset by RRset. Every change of the plan is
// attempted; the errors of all failed ones are returned together, and
// ExternalDNS retries them in its next run.
func (p *Provider) ApplyChanges(ctx context.Context, changes *plan.Changes) error {
	if !changes.HasChanges() {
		return nil
	}
	zones, err := p.managedZones(ctx)
	if err != nil {
		return err
	}

	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	key := func(ep *endpoint.Endpoint) string {
		return normalize(ep.DNSName) + " " + strings.ToUpper(ep.RecordType)
	}
	old := make(map[string]*endpoint.Endpoint)
	for _, ep := range changes.UpdateOld {
		old[key(ep)] = ep
	}
	var errs []error
	for _, ep := range changes.Delete {
		errs = append(errs, p.apply(ctx, zones, "delete", ep, ep))
	}
	for _, ep := range changes.UpdateNew {
		errs = append(errs, p.apply(ctx, zones, "update", ep, old[key(ep)]))
	}
	for _, ep := range changes.Create {
		errs = append(errs, p.apply(ctx, zones, "create", ep, nil))
	}
	return errors.Join(errs...)
}

// apply sets the enabled records of the endpoint's RRset to its targets, or
// removes them for "delete". Disabled records, which ExternalDNS does not
// see, are kept.
func (p *Provider) apply(ctx context.Context, zones []zone, action string, ep, expected *endpoint.Endpoint) (err error) {
	defer func() { observe(action, err, p.opts.DryRun) }()
	deleting := action == "delete"
	name, recordType := normalize(ep.DNSName), strings.ToUpper(ep.RecordType)
	log := p.log.With("action", action, "name", name, "type", recordType)

	if ep.SetIdentifier != "" {
		return fmt.Errorf("%s %s: set identifiers (routing policies) are not supported by Poweradmin", name, recordType)
	}
	if !supportedTypes[recordType] {
		return fmt.Errorf("%s %s: record type is not supported", name, recordType)
	}
	if !p.filter.Match(name) {
		return fmt.Errorf("%s %s: name is outside the domain filter", name, recordType)
	}
	z, ok := zoneFor(zones, name)
	if !ok {
		return fmt.Errorf("%s %s: no managed Poweradmin zone contains the name", name, recordType)
	}
	log = log.With("zone", z.name)

	var records []poweradmin.RRSetRecord
	if !deleting {
		if len(ep.Targets) == 0 {
			return fmt.Errorf("%s %s: empty targets", name, recordType)
		}
		for _, t := range ep.Targets {
			rec, err := toRecord(recordType, t)
			if err != nil {
				return fmt.Errorf("%s %s: %w", name, recordType, err)
			}
			records = append(records, rec)
		}
	}

	current, _, err := p.client.RRSet.Get(ctx, z.id, name, recordType)
	switch {
	case poweradmin.IsNotFound(err):
		current = nil
	case err != nil:
		return fmt.Errorf("reading %s %s in zone %s: %w", name, recordType, z.name, err)
	}

	var visible *endpoint.Endpoint
	if current != nil {
		visible = toEndpoint(z.name, current)
	}
	if deleting && visible == nil {
		return nil
	}
	if action == "create" && visible != nil {
		if matchesPlan(visible, ep) {
			return nil
		}
		return fmt.Errorf("%s %s already exists, refresh plan", name, recordType)
	}
	if expected != nil && !matchesPlan(visible, expected) {
		return fmt.Errorf("%s %s changed, refresh plan", name, recordType)
	}
	ttl := p.opts.DefaultTTL
	if !deleting && ep.RecordTTL.IsConfigured() {
		ttl = int(ep.RecordTTL)
	} else if current != nil {
		ttl = current.TTL
	}
	if current != nil {
		for _, rec := range current.Records {
			if rec.Disabled {
				records = append(records, rec)
			}
		}
	}

	if p.opts.DryRun {
		log.Info("dry run: not changing the record", "targets", targetsOf(recordType, records), "ttl", ttl)
		return nil
	}

	if len(records) == 0 {
		if current == nil {
			return nil
		}
		if _, err := p.client.RRSet.Delete(ctx, z.id, name, recordType); err != nil && !poweradmin.IsNotFound(err) {
			return fmt.Errorf("deleting %s %s in zone %s: %w", name, recordType, z.name, err)
		}
		log.Info("deleted record")
		return nil
	}

	if recordType == endpoint.RecordTypeTXT {
		for i := range records {
			records[i].Content = unquoteTXT(records[i].Content)
		}
	}
	if _, err := p.client.RRSet.Upsert(ctx, z.id, poweradmin.RRSetUpsertOpts{
		Name: name, Type: recordType, TTL: ttl, Records: records,
	}); err != nil {
		return fmt.Errorf("writing %s %s in zone %s: %w", name, recordType, z.name, err)
	}
	log.Info("wrote record", "targets", targetsOf(recordType, records), "ttl", ttl)
	return nil
}

func targetsOf(recordType string, records []poweradmin.RRSetRecord) []string {
	out := make([]string, 0, len(records))
	for _, r := range records {
		t := toTarget(recordType, r)
		if r.Disabled {
			t += " (disabled)"
		}
		out = append(out, t)
	}
	return out
}

// managedZones returns the zones the API key may access that pass the domain
// filter, from a cache that is refreshed after ZoneCacheTTL.
func (p *Provider) managedZones(ctx context.Context) ([]zone, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.zones != nil && p.now().Before(p.zonesUntil) {
		return p.zones, nil
	}

	all, err := p.client.Zone.All(ctx)
	if err != nil {
		if isAccessDenied(err) {
			return nil, fmt.Errorf("listing Poweradmin zones: the API key was rejected: %w", err)
		}
		return nil, fmt.Errorf("listing Poweradmin zones: %w", err)
	}
	zones := []zone{}
	for _, z := range all {
		name := normalize(z.Name)
		// MatchParent keeps the zone example.com for DOMAIN_FILTER=sub.example.com;
		// Records and ApplyChanges still only see names below the filter.
		if p.filter.Match(name) || p.filter.MatchParent(name) {
			zones = append(zones, zone{id: z.ID, name: name})
		}
	}
	slices.SortFunc(zones, func(a, b zone) int { return strings.Compare(a.name, b.name) })
	if len(zones) == 0 {
		p.log.Warn("no Poweradmin zone matches the domain filter; check DOMAIN_FILTER and the zones the API key may access")
	}
	p.zones, p.zonesUntil = zones, p.now().Add(p.opts.ZoneCacheTTL)
	return zones, nil
}

// zoneFor returns the most specific zone that contains name.
func zoneFor(zones []zone, name string) (zone, bool) {
	var best zone
	for _, z := range zones {
		if inZone(name, z.name) && len(z.name) > len(best.name) {
			best = z
		}
	}
	return best, best.name != ""
}

func isAccessDenied(err error) bool {
	var apiErr *poweradmin.APIError
	return errors.As(err, &apiErr) &&
		(apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden)
}

func matchesPlan(actual, expected *endpoint.Endpoint) bool {
	if actual == nil || (expected.RecordTTL.IsConfigured() && actual.RecordTTL != expected.RecordTTL) {
		return false
	}
	targets := slices.Clone(expected.Targets)
	for i, t := range targets {
		targets[i] = canonicalTarget(actual.RecordType, t)
	}
	return actual.Targets.Same(targets)
}
