// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

//go:build live

package omada

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"testing"
	"time"
)

// TestLiveSurfaceParity reads every resource that has an Open API mapping
// through both surfaces of a real controller and checks they agree: the same
// objects (by id) with the same modelled fields. It only issues GETs.
//
// It is the first half of confirming a mapping live (DESIGN.md §2.7c); the
// write half is an apply with prefer_openapi against throwaway objects. Run:
//
//	OMADA_URL=… OMADA_USERNAME=… OMADA_PASSWORD=… \
//	OMADA_OPENAPI_CLIENT_ID=… OMADA_OPENAPI_CLIENT_SECRET=… [OMADA_SITE=…] \
//	go test -tags live -run TestLiveSurfaceParity -v ./internal/omada/
//
// The build tag keeps it out of `make test` and CI, which have no controller.
func TestLiveSurfaceParity(t *testing.T) {
	env := func(k string) string {
		v := os.Getenv(k)
		if v == "" && k != "OMADA_SITE" {
			t.Skipf("%s not set; this test needs a live controller", k)
		}
		return v
	}
	cfg := Config{
		URL: env("OMADA_URL"), Username: env("OMADA_USERNAME"), Password: env("OMADA_PASSWORD"),
		OpenAPIClientID: env("OMADA_OPENAPI_CLIENT_ID"), OpenAPIClientSecret: env("OMADA_OPENAPI_CLIENT_SECRET"),
		SkipTLSVerify: true,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	web, err := NewClientWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("web client: %v", err)
	}
	cfg.PreferOpenAPI = true
	open, err := NewClientWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("open api client: %v", err)
	}
	site, err := web.ResolveSiteID(ctx, env("OMADA_SITE"))
	if err != nil {
		t.Fatalf("resolving site: %v", err)
	}

	type lister func(*Client) (map[string]any, error)
	byID := func(items any, key func(int) string) map[string]any {
		out := map[string]any{}
		v := reflect.ValueOf(items)
		for i := 0; i < v.Len(); i++ {
			out[key(i)] = v.Index(i).Interface()
		}
		return out
	}
	cases := map[string]lister{
		"lan dns": func(c *Client) (map[string]any, error) {
			l, err := c.ListLanDNS(ctx, site)
			return byID(l, func(i int) string { return l[i].ID }), err
		},
		"static routes": func(c *Client) (map[string]any, error) {
			l, err := c.ListStaticRoutes(ctx, site)
			return byID(l, func(i int) string { return l[i].ID }), err
		},
		"mdns": func(c *Client) (map[string]any, error) {
			l, err := c.ListMDNS(ctx, site)
			return byID(l, func(i int) string { return l[i].ID }), err
		},
		"dhcp reservations": func(c *Client) (map[string]any, error) {
			l, err := c.ListDHCPReservations(ctx, site)
			return byID(l, func(i int) string { return l[i].MAC }), err
		},
	}

	names := make([]string, 0, len(cases))
	for n := range cases {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			w, err := cases[name](web)
			if err != nil {
				t.Fatalf("web api: %v", err)
			}
			o, err := cases[name](open)
			if err != nil {
				t.Fatalf("open api: %v", err)
			}
			t.Logf("%d on the web api, %d on the open api", len(w), len(o))
			if len(w) == 0 {
				t.Logf("nothing to compare: the site has no %s", name)
			}
			for id, wv := range w {
				ov, ok := o[id]
				if !ok {
					t.Errorf("%s: on the web api only", id)
					continue
				}
				if !reflect.DeepEqual(wv, ov) {
					wj, _ := json.Marshal(wv)
					oj, _ := json.Marshal(ov)
					t.Errorf("%s differs\n  web:     %s\n  openapi: %s", id, wj, oj)
				}
			}
			for id := range o {
				if _, ok := w[id]; !ok {
					t.Errorf("%s: on the open api only", id)
				}
			}
		})
	}
}
