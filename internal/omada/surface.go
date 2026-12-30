// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// The controller answers on two surfaces: the undocumented web API
// (/{omadacId}/api/v2/…) and TP-Link's documented Open API
// (/openapi/v1/{omadacId}/…). For most site configuration the Open API serves
// the same object under a different path, with its own pagination parameters,
// sometimes a different verb, and now and then a field in a different place.
//
// A resource that has been moved over describes its collection on both
// surfaces with an endpoint, and sends every call through it. Which surface is
// used is decided once per client: the Open API when the practitioner opted in
// with prefer_openapi *and* configured Open API credentials, the web API
// otherwise. The opt-in exists because every Open API mapping must be
// confirmed against a live controller before it is the default (AGENTS.md:
// provisional mappings), and this provider configures the network it runs
// over.

// ErrNotFound marks an object that a successful read did not return, as opposed
// to a read that failed. Only the former means the object is gone from the
// controller.
var ErrNotFound = errors.New("not found")

// UsesOpenAPI reports whether resources with an Open API mapping go there.
func (c *Client) UsesOpenAPI() bool {
	return c.preferOpenAPI && c.openAPIConfigured()
}

// endpoint is one collection's address on whichever surface the client uses.
type endpoint struct {
	open bool
	base string // full path on the chosen surface, without pagination
}

// endpoint picks the surface for a site-scoped collection. webSuffix and
// openSuffix are the paths below /sites/{siteId} on each surface.
func (c *Client) endpoint(siteID, webSuffix, openSuffix string) endpoint {
	if c.UsesOpenAPI() {
		return endpoint{open: true, base: c.OpenAPIPath(siteID, openSuffix)}
	}
	return endpoint{base: fmt.Sprintf("/sites/%s%s", siteID, webSuffix)}
}

// item is the path of one member of the collection.
func (e endpoint) item(key string) string { return e.base + "/" + key }

// pick returns the web or Open API variant of a value, e.g. an update verb
// that differs between the surfaces.
func (e endpoint) pick(web, open string) string {
	if e.open {
		return open
	}
	return web
}

// send performs a request on the endpoint's surface.
func (c *Client) send(ctx context.Context, e endpoint, method, path string, body, out any) error {
	if e.open {
		return c.DoOpenAPI(ctx, method, path, body, out)
	}
	return c.Do(ctx, method, path, body, out)
}

// listEndpoint fetches every page of the endpoint's collection into T.
func listEndpoint[T any](ctx context.Context, c *Client, what string, e endpoint) ([]T, error) {
	if e.open {
		return listAllOpenAPI[T](ctx, c, what, e.base)
	}
	return listAll[T](ctx, c, what, e.base)
}

// openAPIPageSize is the per-request page size for Open API collections. The
// spec allows 1–1000; 100 matches the web API's page size.
const openAPIPageSize = 100

// openAPIPageURL appends the Open API's pagination query. It is spelled
// differently from the web API's (page/pageSize, not currentPage/
// currentPageSize), and it is mandatory: without it a collection GET answers
// -1001 rather than returning the first page.
func openAPIPageURL(base string, page, size int) string {
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return fmt.Sprintf("%s%spage=%d&pageSize=%d", base, sep, page, size)
}

// listAllOpenAPI is listAll for an Open API collection.
func listAllOpenAPI[T any](ctx context.Context, c *Client, what, base string) ([]T, error) {
	var all []T
	for page := 1; ; page++ {
		var pr PaginatedResult
		if err := c.DoOpenAPI(ctx, "GET", openAPIPageURL(base, page, openAPIPageSize), nil, &pr); err != nil {
			return nil, fmt.Errorf("listing %s: %w", what, err)
		}
		var chunk []T
		if len(pr.Data) > 0 {
			if err := json.Unmarshal(pr.Data, &chunk); err != nil {
				return nil, fmt.Errorf("decoding %s page %d: %w", what, page, err)
			}
		}
		all = append(all, chunk...)
		if len(all) >= pr.TotalRows || len(chunk) == 0 {
			break
		}
	}
	return all, nil
}
