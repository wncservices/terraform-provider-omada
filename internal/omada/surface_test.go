// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newOpenAPIClient returns a client that prefers the Open API. handle answers
// everything except login and the token grant with a raw envelope.
func newOpenAPIClient(t *testing.T, handle func(method, path string) string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := `{"errorCode":0,"result":{"token":"t"}}`
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/info"):
			body = `{"errorCode":0,"result":{"omadacId":"abc123"}}`
		case r.URL.Path == "/openapi/authorize/token":
			body = `{"errorCode":0,"result":{"accessToken":"a","expiresIn":7200}}`
		case strings.HasPrefix(r.URL.Path, "/openapi/"):
			body = handle(r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := NewClientWithConfig(context.Background(), Config{
		URL: srv.URL, Username: "u", Password: "example-password",
		OpenAPIClientID: "id", OpenAPIClientSecret: "example-secret", PreferOpenAPI: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A failed read must not look like a deleted object: Terraform would drop it
// from state and create a duplicate.
func TestNotFoundIsDistinctFromAFailedRead(t *testing.T) {
	gets := map[string]func(*Client) error{
		"lan dns": func(c *Client) error { _, err := c.GetLanDNS(context.Background(), "s", "x"); return err },
		"mdns":    func(c *Client) error { _, err := c.GetMDNS(context.Background(), "s", "x"); return err },
		"route":   func(c *Client) error { _, err := c.GetStaticRoute(context.Background(), "s", "x"); return err },
		"dhcp": func(c *Client) error {
			_, err := c.GetDHCPReservationByMAC(context.Background(), "s", "x")
			return err
		},
	}
	empty := newOpenAPIClient(t, func(string, string) string { return `{"errorCode":0,"result":{"totalRows":0,"data":[]}}` })
	failing := newOpenAPIClient(t, func(string, string) string { return `{"errorCode":-1,"msg":"General error."}` })
	for name, get := range gets {
		if err := get(empty); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: missing object gave %v, want ErrNotFound", name, err)
		}
		if err := get(failing); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("%s: failed read gave %v, want an error other than ErrNotFound", name, err)
		}
	}
}

func TestCreateDHCPReservationReturnsItWhenNamingFails(t *testing.T) {
	c := newOpenAPIClient(t, func(method, _ string) string {
		switch method {
		case http.MethodPatch:
			return `{"errorCode":-1,"msg":"General error."}`
		case http.MethodPost:
			return `{"errorCode":0}`
		}
		return `{"errorCode":0,"result":{"totalRows":1,"data":[{"id":"r1","mac":"00-00-5E-00-53-01","name":"00-00-5E-00-53-01"}]}}`
	})
	got, err := c.CreateDHCPReservation(context.Background(), "s", DHCPReservation{MAC: "00-00-5E-00-53-01", Name: "nas"})
	if err == nil || got == nil || got.ID != "r1" {
		t.Fatalf("got %+v, %v; want the created reservation and an error", got, err)
	}
}
