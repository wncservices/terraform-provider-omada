// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
)

// The mock serves the Open API side of a resource that has been moved over
// (internal/omada/surface.go) as a facade over the web-API handler that already
// holds that resource's state. The facade enforces the Open API's own contract
// as written in TP-Link's 6.3 spec — access token, verbs, mandatory paging, the
// body's allowed and required keys — and translates the request to the web
// API's shape before handing it on. So the two surfaces share one store, and a
// client that sends the web API's body to the Open API fails here, not on a
// live controller.
//
// withOpenAPIStrict additionally makes the web-API routes of those resources
// answer -1600, so an acceptance test run with it proves the provider really
// went through the Open API rather than quietly falling back.

const (
	mockOpenAPISite = "/openapi/v1/abc123/sites/site-1"
	mockWebSite     = "/abc123/api/v2/sites/site-1"
)

func withOpenAPIStrict() mockOption {
	return func(c *mockConfig) { c.openAPIStrict = true }
}

// openAPIMockRoute is one Open API collection and the web route behind it.
type openAPIMockRoute struct {
	open, web string

	// Open API verb → web API verb, for the collection and for /{key}.
	collection, item map[string]string

	// Body keys the Open API accepts (nested keys dotted, e.g. "ap.serviceVlan")
	// and the top-level ones it requires.
	allowed, required []string

	// toWeb reshapes an Open API body into the web API's; fromWeb reshapes one
	// object of a web API result into the Open API's. Either may be nil.
	toWeb, fromWeb func(map[string]any) map[string]any
}

var openAPIMockRoutes = []openAPIMockRoute{
	{
		open: "/setting/lan/dns", web: "/setting/lan/dns",
		collection: map[string]string{"GET": "GET", "POST": "POST"},
		item:       map[string]string{"PATCH": "PATCH", "DELETE": "DELETE"},
		allowed: []string{"enable", "name", "domain", "aliases", "type", "ipAddresses", "ipv6Addresses",
			"cname", "dnsServers", "lanNetworkIds", "customTtl", "ttl"},
		required: []string{"enable", "name", "domain", "type"},
	},
	{
		open: "/routing/static-routings", web: "/setting/transmission/staticRoutings",
		collection: map[string]string{"GET": "GET", "POST": "POST"},
		item:       map[string]string{"PUT": "PUT", "DELETE": "DELETE"},
		allowed: []string{"name", "status", "destinations", "routeType", "nextHopIp", "interfaceType",
			"interfaceId", "metric"},
		required: []string{"name", "status", "destinations", "routeType", "metric"},
	},
	{
		open: "/setting/service/mdns", web: "/setting/service/mdns",
		collection: map[string]string{"GET": "GET", "POST": "POST"},
		item:       map[string]string{"PATCH": "PUT", "DELETE": "DELETE"},
		allowed: []string{"name", "status", "profileIds", "type", "ap.serviceVlan", "ap.clientVlan",
			"osg.serviceNetworks", "osg.clientNetworks"},
		required: []string{"name", "status", "profileIds"},
		// The web API keeps the Bonjour profile ids inside `ap`.
		toWeb: func(in map[string]any) map[string]any {
			ap, _ := in["ap"].(map[string]any)
			if ap == nil {
				ap = map[string]any{}
			}
			ap["profileIds"] = in["profileIds"]
			in["ap"] = ap
			delete(in, "profileIds")
			return in
		},
		fromWeb: func(m map[string]any) map[string]any {
			if ap, ok := m["ap"].(map[string]any); ok {
				m["profileIds"] = ap["profileIds"]
				delete(ap, "profileIds")
			}
			return m
		},
	},
	{
		open: "/setting/service/dhcp", web: "/setting/service/dhcp",
		collection: map[string]string{"GET": "GET", "POST": "POST"},
		item:       map[string]string{"PATCH": "PUT", "DELETE": "DELETE"},
		allowed: []string{"netId", "mac", "ip", "options", "description", "status", "confirmConflict",
			"serverType", "serverMac", "serverStackId"},
		// `name` is the client's, not the reservation's: the controller ignores
		// it here, and the mock refuses it so a client that sends it is caught.
		// Naming goes through PATCH /clients/{mac}/name (provider_test.go).
		required: []string{"netId", "mac", "status"},
	},
}

// registerOpenAPIFacade serves every openAPIMockRoutes entry on mux, delegating
// to web, the handler that holds the web-API routes.
func registerOpenAPIFacade(mux *http.ServeMux, web http.Handler) {
	for _, rt := range openAPIMockRoutes {
		h := rt.serve(web)
		mux.HandleFunc(mockOpenAPISite+rt.open, h)
		mux.HandleFunc(mockOpenAPISite+rt.open+"/", h)
	}
}

func (rt openAPIMockRoute) serve(web http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "AccessToken=oa-token" {
			writeEnvelope(w, -44116, "Open API Authorized failed", nil)
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, mockOpenAPISite+rt.open)
		verbs := rt.collection
		if rest != "" {
			verbs = rt.item
		}
		webMethod, ok := verbs[r.Method]
		if !ok {
			writeEnvelope(w, -1600, "Unsupported request path.", nil)
			return
		}

		query := url.Values{}
		if rest == "" && r.Method == http.MethodGet {
			page, size := r.URL.Query().Get("page"), r.URL.Query().Get("pageSize")
			if page == "" || size == "" {
				// What a live controller answers for a paginated collection
				// asked for without its paging parameters.
				writeEnvelope(w, -1001, "Invalid request parameters.", nil)
				return
			}
			query.Set("currentPage", page)
			query.Set("currentPageSize", size)
		}

		var body []byte
		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch {
			var in map[string]any
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				writeEnvelope(w, -1001, "Invalid request parameters.", nil)
				return
			}
			if msg := checkOpenAPIBody(in, rt.allowed, rt.required, ""); msg != "" {
				writeEnvelope(w, -1001, msg, nil)
				return
			}
			if rt.toWeb != nil {
				in = rt.toWeb(in)
			}
			body, _ = json.Marshal(in)
		}

		target := mockWebSite + rt.web + rest
		if len(query) > 0 {
			target += "?" + query.Encode()
		}
		req := httptest.NewRequest(webMethod, target, bytes.NewReader(body))
		req.Header.Set("Csrf-Token", "tok-xyz")
		rec := httptest.NewRecorder()
		web.ServeHTTP(rec, req)

		if rt.fromWeb == nil {
			_, _ = w.Write(rec.Body.Bytes())
			return
		}
		var env struct {
			ErrorCode int             `json:"errorCode"`
			Msg       string          `json:"msg"`
			Result    json.RawMessage `json:"result"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		writeEnvelope(w, env.ErrorCode, env.Msg, reshapeResult(env.Result, rt.fromWeb))
	}
}

// reshapeResult applies fromWeb to a result that is a page ({"data": [...]})
// or a single object, and leaves anything else (null, a bare id) alone.
func reshapeResult(raw json.RawMessage, fromWeb func(map[string]any) map[string]any) any {
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		var other any
		_ = json.Unmarshal(raw, &other)
		return other
	}
	data, isPage := obj["data"].([]any)
	if !isPage {
		return fromWeb(obj)
	}
	for i, d := range data {
		if m, ok := d.(map[string]any); ok {
			data[i] = fromWeb(m)
		}
	}
	return obj
}

// checkOpenAPIBody returns the controller's rejection message for a body with
// a key outside allowed, or without one in required; "" when it is acceptable.
func checkOpenAPIBody(in map[string]any, allowed, required []string, prefix string) string {
	for _, k := range required {
		if _, ok := in[k]; !ok {
			return fmt.Sprintf("Invalid request parameters: %s%s is required.", prefix, k)
		}
	}
	for k, v := range in {
		key := prefix + k
		if slices.Contains(allowed, key) {
			continue
		}
		nested, isObj := v.(map[string]any)
		hasNested := slices.ContainsFunc(allowed, func(a string) bool { return strings.HasPrefix(a, key+".") })
		if isObj && hasNested {
			if msg := checkOpenAPIBody(nested, allowed, nil, key+"."); msg != "" {
				return msg
			}
			continue
		}
		return fmt.Sprintf("Invalid request parameters: unknown field %s.", key)
	}
	return ""
}

// blockWebRoutes wraps the mock so the web-API routes of every resource with
// an Open API mapping answer -1600, as a route that does not exist would.
func blockWebRoutes(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, rt := range openAPIMockRoutes {
			base := mockWebSite + rt.web
			if r.URL.Path == base || strings.HasPrefix(r.URL.Path, base+"/") {
				writeEnvelope(w, -1600, "Unsupported request path. (web API route blocked by withOpenAPIStrict)", nil)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// testProviderConfigPreferOpenAPI is testProviderConfigOpenAPI with the
// resources that have an Open API mapping sent there.
func testProviderConfigPreferOpenAPI(url string) string {
	return fmt.Sprintf(`
provider "omada" {
  url                   = %q
  username              = "admin"
  password              = "secret"
  openapi_client_id     = "oa-client"
  openapi_client_secret = "oa-secret"
  prefer_openapi        = true
  skip_tls_verify       = true
}
`, url)
}
