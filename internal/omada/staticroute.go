// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"context"
	"fmt"
)

// Static route types.
const (
	RouteTypeNextHop = 0
)

// StaticRoute is a gateway static route. Verified against a live v6.2
// controller (/setting/transmission/staticRoutings): create is POST, update is
// PUT (PATCH is rejected), delete is DELETE.
type StaticRoute struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Status       bool     `json:"status"`
	Destinations []string `json:"destinations"`
	RouteType    int      `json:"routeType"`
	NextHopIP    string   `json:"nextHopIp"`
	Metric       int      `json:"metric"`
}

// staticRoutesEndpoint is the route collection. The Open API (6.3 spec) moves
// it to /routing/static-routings and keeps the verbs (POST, PUT /{id}, DELETE
// /{id}). Its body has no `id` and adds interfaceType/interfaceId, which only
// apply to interface routes (routeType 1) and are not modelled.
func (c *Client) staticRoutesEndpoint(siteID string) endpoint {
	return c.endpoint(siteID, "/setting/transmission/staticRoutings", "/routing/static-routings")
}

// staticRouteOpenAPIBody is the Open API create/update body: the route without
// its id, which that surface's schema does not accept.
type staticRouteOpenAPIBody struct {
	Name         string   `json:"name"`
	Status       bool     `json:"status"`
	Destinations []string `json:"destinations"`
	RouteType    int      `json:"routeType"`
	NextHopIP    string   `json:"nextHopIp,omitempty"`
	Metric       int      `json:"metric"`
}

// staticRouteBody is the request body for the endpoint's surface.
func staticRouteBody(e endpoint, in *StaticRoute) any {
	if !e.open {
		return in
	}
	return staticRouteOpenAPIBody{
		Name: in.Name, Status: in.Status, Destinations: in.Destinations,
		RouteType: in.RouteType, NextHopIP: in.NextHopIP, Metric: in.Metric,
	}
}

// ListStaticRoutes returns all static routes for a site.
func (c *Client) ListStaticRoutes(ctx context.Context, siteID string) ([]StaticRoute, error) {
	return listEndpoint[StaticRoute](ctx, c, "static routes", c.staticRoutesEndpoint(siteID))
}

// GetStaticRoute returns one route by id.
func (c *Client) GetStaticRoute(ctx context.Context, siteID, id string) (*StaticRoute, error) {
	routes, err := c.ListStaticRoutes(ctx, siteID)
	if err != nil {
		return nil, err
	}
	for i := range routes {
		if routes[i].ID == id {
			return &routes[i], nil
		}
	}
	return nil, fmt.Errorf("static route %q on site %q: %w", id, siteID, ErrNotFound)
}

// CreateStaticRoute creates a route (null result → resolved by name).
func (c *Client) CreateStaticRoute(ctx context.Context, siteID string, in *StaticRoute) (*StaticRoute, error) {
	if in.Destinations == nil {
		in.Destinations = []string{}
	}
	e := c.staticRoutesEndpoint(siteID)
	if err := c.send(ctx, e, "POST", e.base, staticRouteBody(e, in), nil); err != nil {
		return nil, fmt.Errorf("creating static route: %w", err)
	}
	routes, err := c.ListStaticRoutes(ctx, siteID)
	if err != nil {
		return nil, err
	}
	for i := range routes {
		if routes[i].Name == in.Name {
			return &routes[i], nil
		}
	}
	return nil, fmt.Errorf("static route %q not found after create", in.Name)
}

// UpdateStaticRoute replaces a route (PUT — PATCH is unsupported here).
func (c *Client) UpdateStaticRoute(ctx context.Context, siteID, id string, in *StaticRoute) (*StaticRoute, error) {
	in.ID = id
	if in.Destinations == nil {
		in.Destinations = []string{}
	}
	e := c.staticRoutesEndpoint(siteID)
	if err := c.send(ctx, e, "PUT", e.item(id), staticRouteBody(e, in), nil); err != nil {
		return nil, fmt.Errorf("updating static route %q: %w", id, err)
	}
	return c.GetStaticRoute(ctx, siteID, id)
}

// DeleteStaticRoute removes a route.
func (c *Client) DeleteStaticRoute(ctx context.Context, siteID, id string) error {
	e := c.staticRoutesEndpoint(siteID)
	if err := c.send(ctx, e, "DELETE", e.item(id), nil, nil); err != nil {
		return fmt.Errorf("deleting static route %q: %w", id, err)
	}
	return nil
}
