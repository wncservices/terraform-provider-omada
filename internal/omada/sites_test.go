// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// newSitesController serves the login handshake plus both site lists. When
// v64 is set, `/sites` answers -1600 the way controller 6.4 does (issue #98)
// and `/user/sites` serves the given sites; otherwise `/sites` serves them and
// `/user/sites` doesn't exist. sitesCalls counts requests to `/sites`.
func newSitesController(t *testing.T, v64 bool, sites []map[string]any, sitesCalls *atomic.Int32) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/info", func(w http.ResponseWriter, _ *http.Request) {
		writeEnvelope(w, 0, "", map[string]any{"omadacId": "abc123", "controllerVer": "6.4.0.53", "apiVer": "3", "type": 1})
	})
	mux.HandleFunc("/abc123/api/v2/login", func(w http.ResponseWriter, _ *http.Request) {
		writeEnvelope(w, 0, "", map[string]any{"token": "tok-xyz"})
	})
	list := map[string]any{"totalRows": len(sites), "currentPage": 1, "currentSize": 100, "data": sites}
	mux.HandleFunc("/abc123/api/v2/sites", func(w http.ResponseWriter, _ *http.Request) {
		sitesCalls.Add(1)
		if v64 {
			writeEnvelope(w, -1600, "Unsupported request path.", nil)
			return
		}
		writeEnvelope(w, 0, "", list)
	})
	mux.HandleFunc("/abc123/api/v2/user/sites", func(w http.ResponseWriter, _ *http.Request) {
		if !v64 {
			writeEnvelope(w, -1600, "Unsupported request path.", nil)
			return
		}
		writeEnvelope(w, 0, "", list)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestListSitesFallsBackToUserSites(t *testing.T) {
	var calls atomic.Int32
	srv := newSitesController(t, true, []map[string]any{
		{"id": "site-1", "name": "Home", "type": 0, "favorite": false, "overrides": 0},
	}, &calls)

	c, err := NewClient(context.Background(), srv.URL, "admin", "secret", true)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	for i := range 2 {
		sites, err := c.ListSites(context.Background())
		if err != nil {
			t.Fatalf("ListSites call %d: %v", i+1, err)
		}
		if len(sites) != 1 || sites[0].ID != "site-1" || sites[0].Name != "Home" {
			t.Fatalf("ListSites call %d = %+v, want the one site from /user/sites", i+1, sites)
		}
	}
	// The unsupported /sites list is asked once, then remembered.
	if got := calls.Load(); got != 1 {
		t.Errorf("/sites requested %d times, want 1", got)
	}

	// With no primary flag, an empty name still resolves to the only site.
	s, err := c.ResolveSite(context.Background(), "")
	if err != nil {
		t.Fatalf("ResolveSite(\"\"): %v", err)
	}
	if s.ID != "site-1" {
		t.Errorf("ResolveSite(\"\") = %+v, want site-1", s)
	}
}

func TestListSitesKeepsClassicPathOnOlderControllers(t *testing.T) {
	var calls atomic.Int32
	srv := newSitesController(t, false, []map[string]any{
		{"id": "site-1", "name": "Home", "primary": false},
		{"id": "site-2", "name": "Office", "primary": true},
	}, &calls)

	c, err := NewClient(context.Background(), srv.URL, "admin", "secret", true)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	s, err := c.ResolveSite(context.Background(), "")
	if err != nil {
		t.Fatalf("ResolveSite(\"\"): %v", err)
	}
	if s.ID != "site-2" {
		t.Errorf("ResolveSite(\"\") = %+v, want the primary site-2", s)
	}
	if c.userSites.Load() {
		t.Error("client switched to /user/sites although /sites answered")
	}
}

func TestResolveSiteWithoutPrimaryAmongSeveral(t *testing.T) {
	var calls atomic.Int32
	srv := newSitesController(t, true, []map[string]any{
		{"id": "site-1", "name": "Home"},
		{"id": "site-2", "name": "Office"},
	}, &calls)

	c, err := NewClient(context.Background(), srv.URL, "admin", "secret", true)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	// Naming a site still works.
	if s, err := c.ResolveSite(context.Background(), "Office"); err != nil || s.ID != "site-2" {
		t.Fatalf("ResolveSite(\"Office\") = %+v, %v; want site-2", s, err)
	}

	// No name and no primary flag: the error lists the sites to choose from.
	_, err = c.ResolveSite(context.Background(), "")
	if err == nil {
		t.Fatal("ResolveSite(\"\") succeeded with two sites and no primary flag")
	}
	for _, want := range []string{`"Home"`, `"Office"`, "`site`"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}
