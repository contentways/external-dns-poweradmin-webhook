// Copyright (c) 2026 contentways
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/contentways/poweradmin-go/v5/poweradmin"
	"sigs.k8s.io/external-dns/endpoint"
)

// supportedTypes are the record types the webhook reads and writes. Other
// types in a zone (SOA, CAA, DNSKEY, ...) are invisible to ExternalDNS.
var supportedTypes = map[string]bool{
	endpoint.RecordTypeA:     true,
	endpoint.RecordTypeAAAA:  true,
	endpoint.RecordTypeCNAME: true,
	endpoint.RecordTypeTXT:   true,
	endpoint.RecordTypeMX:    true,
	endpoint.RecordTypeSRV:   true,
	endpoint.RecordTypeNS:    true,
	endpoint.RecordTypePTR:   true,
}

// normalize turns a DNS name into the form Poweradmin stores: lower case,
// without the trailing dot.
func normalize(name string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
}

// inZone reports whether name is the zone apex or below it.
func inZone(name, zone string) bool {
	return name == zone || strings.HasSuffix(name, "."+zone)
}

// trimHost strips the trailing dot of a host name, but keeps the root "."
// of a null MX (RFC 7505) or an SRV without service.
func trimHost(host string) string {
	if host == "." {
		return host
	}
	return strings.TrimSuffix(host, ".")
}

// quoteTXT returns TXT content in the quoted presentation form, which is how
// ExternalDNS writes its registry records. Poweradmin returns the content with
// or without quotes depending on its backend, so both sides are compared in
// this form.
func quoteTXT(s string) string {
	if isQuoted(s) {
		return s
	}
	return strconv.Quote(s)
}

// unquoteTXT returns the bare TXT content that the Poweradmin API expects.
func unquoteTXT(s string) string {
	if !isQuoted(s) {
		return s
	}
	if u, err := strconv.Unquote(s); err == nil {
		return u
	}
	return s[1 : len(s)-1]
}

func isQuoted(s string) bool {
	return len(s) >= 2 && strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`)
}

// canonicalTarget brings a target into the form Records returns, so the
// ExternalDNS plan compares like with like.
func canonicalTarget(recordType, target string) string {
	target = strings.TrimSpace(target)
	switch recordType {
	case endpoint.RecordTypeTXT:
		return quoteTXT(target)
	case endpoint.RecordTypeCNAME, endpoint.RecordTypeNS, endpoint.RecordTypePTR:
		return normalize(target)
	case endpoint.RecordTypeMX, endpoint.RecordTypeSRV:
		fields := strings.Fields(target)
		if len(fields) > 0 {
			fields[len(fields)-1] = strings.ToLower(trimHost(fields[len(fields)-1]))
		}
		return strings.Join(fields, " ")
	default:
		return target
	}
}

// toTarget converts a Poweradmin record into an ExternalDNS target. MX and SRV
// carry the priority in the target; Poweradmin keeps it in a separate field.
func toTarget(recordType string, rec poweradmin.RRSetRecord) string {
	switch recordType {
	case endpoint.RecordTypeMX, endpoint.RecordTypeSRV:
		return canonicalTarget(recordType, fmt.Sprintf("%d %s", rec.Priority, rec.Content))
	default:
		return canonicalTarget(recordType, rec.Content)
	}
}

// toRecord converts an ExternalDNS target into a Poweradmin record.
func toRecord(recordType, target string) (poweradmin.RRSetRecord, error) {
	target = canonicalTarget(recordType, target)
	switch recordType {
	case endpoint.RecordTypeMX, endpoint.RecordTypeSRV:
		want := map[string]int{endpoint.RecordTypeMX: 2, endpoint.RecordTypeSRV: 4}[recordType]
		fields := strings.Fields(target)
		if len(fields) != want {
			format := map[string]string{
				endpoint.RecordTypeMX:  "<priority> <host>",
				endpoint.RecordTypeSRV: "<priority> <weight> <port> <host>",
			}[recordType]
			return poweradmin.RRSetRecord{}, fmt.Errorf("invalid %s target %q, expected %q", recordType, target, format)
		}
		for _, f := range fields[:want-1] {
			if n, err := strconv.ParseUint(f, 10, 16); err != nil || n > 65535 {
				return poweradmin.RRSetRecord{}, fmt.Errorf("invalid %s target %q: %q is not a number from 0 to 65535", recordType, target, f)
			}
		}
		prio, _ := strconv.Atoi(fields[0])
		return poweradmin.RRSetRecord{Content: strings.Join(fields[1:], " "), Priority: prio}, nil
	case endpoint.RecordTypeTXT:
		return poweradmin.RRSetRecord{Content: unquoteTXT(target)}, nil
	default:
		return poweradmin.RRSetRecord{Content: target}, nil
	}
}

// toEndpoint converts a Poweradmin RRset into an ExternalDNS endpoint. It
// returns nil for unsupported types and for RRsets without enabled records.
func toEndpoint(zone string, rr *poweradmin.RRSet) *endpoint.Endpoint {
	recordType := strings.ToUpper(rr.Type)
	if !supportedTypes[recordType] {
		return nil
	}
	var targets []string
	for _, rec := range rr.Records {
		if !rec.Disabled {
			targets = append(targets, toTarget(recordType, rec))
		}
	}
	if len(targets) == 0 {
		return nil
	}
	return endpoint.NewEndpointWithTTL(absolute(rr.Name, zone), recordType, endpoint.TTL(rr.TTL), targets...)
}

// absolute returns the absolute name of a record Poweradmin returned. The API
// answers with absolute names; "@" and relative names are handled anyway.
func absolute(name, zone string) string {
	name = normalize(name)
	switch {
	case name == "" || name == "@":
		return zone
	case inZone(name, zone):
		return name
	default:
		return name + "." + zone
	}
}
