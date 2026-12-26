// Copyright (c) 2026 contentways
// SPDX-License-Identifier: Apache-2.0

// Package fakeapi is an in-memory Poweradmin API v2 for tests: zone listing
// and the RRset endpoints, with an API key and optionally quoted TXT contents.
package fakeapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// APIKey is the key the fake accepts.
const APIKey = "test-key"

// RRSet is an RRset as the API transmits it.
type RRSet struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	TTL     int      `json:"ttl"`
	Records []Record `json:"records"`
}

// Record is a record of an RRset.
type Record struct {
	Content  string `json:"content"`
	Priority int    `json:"priority"`
	Disabled bool   `json:"disabled"`
}

// API is the fake. Its fields may be changed between requests.
type API struct {
	URL string

	t      *testing.T
	mu     sync.Mutex
	zones  map[int]string
	rrsets map[int]map[string]RRSet // zone id -> "name|type"

	// QuoteTXT makes the API return TXT contents in quotes, as Poweradmin
	// does on some backends.
	QuoteTXT bool
	// Status, when set, answers every authenticated request.
	Status int
	// Calls counts requests by "METHOD path-kind", e.g. "GET zones".
	Calls map[string]int
}

// New starts a fake with the given zones, numbered from 1.
func New(t *testing.T, zones ...string) *API {
	f := &API{t: t, zones: map[int]string{}, rrsets: map[int]map[string]RRSet{}, Calls: map[string]int{}}
	for i, z := range zones {
		f.zones[i+1] = z
		f.rrsets[i+1] = map[string]RRSet{}
	}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

// Seed stores an RRset in the zone with the given id.
func (f *API) Seed(zoneID int, rr RRSet) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rrsets[zoneID][rr.Name+"|"+rr.Type] = rr
}

// Get returns an RRset of a zone.
func (f *API) Get(zoneID int, name, recordType string) (RRSet, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rr, ok := f.rrsets[zoneID][name+"|"+recordType]
	return rr, ok
}

// Count returns the number of RRsets in a zone.
func (f *API) Count(zoneID int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.rrsets[zoneID])
}

// CallCount returns how often a kind of request was made.
func (f *API) CallCount(kind string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Calls[kind]
}

func (f *API) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+APIKey {
		writeError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v2/")
	parts := strings.Split(path, "/")

	f.mu.Lock()
	defer f.mu.Unlock()

	kind := r.Method + " " + parts[0]
	if len(parts) >= 3 {
		kind = r.Method + " " + parts[2]
		if len(parts) == 5 {
			kind += "/item"
		}
	}
	f.Calls[kind]++

	if f.Status != 0 {
		writeError(w, f.Status, http.StatusText(f.Status))
		return
	}

	switch {
	case r.Method == http.MethodGet && path == "zones":
		name := r.URL.Query().Get("name")
		zones := []map[string]any{}
		for id, z := range f.zones {
			if name == "" || z == name {
				zones = append(zones, map[string]any{"id": id, "name": z, "type": "NATIVE"})
			}
		}
		writeData(w, http.StatusOK, map[string]any{"zones": zones})

	case len(parts) >= 3 && parts[0] == "zones" && parts[2] == "rrsets":
		id, _ := strconv.Atoi(parts[1])
		zoneName, ok := f.zones[id]
		if !ok {
			writeError(w, http.StatusNotFound, "Zone not found")
			return
		}
		f.serveRRSets(w, r, id, zoneName, parts[3:])

	default:
		writeError(w, http.StatusNotFound, "Not found: "+r.Method+" "+r.URL.Path)
	}
}

func (f *API) serveRRSets(w http.ResponseWriter, r *http.Request, zoneID int, zoneName string, rest []string) {
	switch {
	case r.Method == http.MethodGet && len(rest) == 0:
		list := []RRSet{}
		for _, rr := range f.rrsets[zoneID] {
			list = append(list, f.out(rr))
		}
		writeData(w, http.StatusOK, map[string]any{"rrsets": list})

	case r.Method == http.MethodGet && len(rest) == 2:
		rr, ok := f.rrsets[zoneID][fqdn(rest[0], zoneName)+"|"+rest[1]]
		if !ok {
			writeError(w, http.StatusNotFound, "RRSet not found")
			return
		}
		writeData(w, http.StatusOK, map[string]any{"rrset": f.out(rr)})

	case r.Method == http.MethodPut && len(rest) == 0:
		var req RRSet
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if len(req.Records) == 0 {
			writeError(w, http.StatusBadRequest, "records must not be empty")
			return
		}
		for _, rec := range req.Records {
			if req.Type == "TXT" && strings.HasPrefix(rec.Content, `"`) {
				f.t.Errorf("TXT content sent quoted: %q", rec.Content)
			}
			if strings.HasSuffix(rec.Content, ".") && rec.Content != "." {
				f.t.Errorf("%s content sent with trailing dot: %q", req.Type, rec.Content)
			}
		}
		req.Name = fqdn(req.Name, zoneName)
		f.rrsets[zoneID][req.Name+"|"+req.Type] = req
		writeData(w, http.StatusOK, nil)

	case r.Method == http.MethodDelete && len(rest) == 2:
		key := fqdn(rest[0], zoneName) + "|" + rest[1]
		if _, ok := f.rrsets[zoneID][key]; !ok {
			writeError(w, http.StatusNotFound, "RRSet not found")
			return
		}
		delete(f.rrsets[zoneID], key)
		w.WriteHeader(http.StatusNoContent)

	default:
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
	}
}

func (f *API) out(rr RRSet) RRSet {
	rr.Records = append([]Record(nil), rr.Records...)
	if f.QuoteTXT && rr.Type == "TXT" {
		for i := range rr.Records {
			rr.Records[i].Content = strconv.Quote(rr.Records[i].Content)
		}
	}
	return rr
}

// fqdn mirrors Poweradmin, which accepts relative and absolute names.
func fqdn(name, zone string) string {
	name = strings.TrimSuffix(name, ".")
	if name == "@" || name == zone || name == "" {
		return zone
	}
	if strings.HasSuffix(name, "."+zone) {
		return name
	}
	return name + "." + zone
}

func writeData(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "message": msg, "data": nil})
}
