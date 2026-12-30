// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"context"
	"fmt"
)

// MDNSReflector is an mDNS reflection rule (bridges mDNS between VLANs).
// Verified against a live v6.2 controller (/setting/service/mdns). Create
// returns null; update uses PUT.
type MDNSReflector struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Status bool      `json:"status"`
	Type   int       `json:"type"`
	AP     MDNSAPCfg `json:"ap"`
}

// MDNSAPCfg is the AP-based reflection config.
type MDNSAPCfg struct {
	ProfileIDs  []string `json:"profileIds"`
	ServiceVlan string   `json:"serviceVlan"`
	ClientVlan  string   `json:"clientVlan"`
}

// MDNSInput is the create/update payload.
type MDNSInput struct {
	ID     string    `json:"id,omitempty"`
	Name   string    `json:"name"`
	Status bool      `json:"status"`
	Type   int       `json:"type"`
	AP     MDNSAPCfg `json:"ap"`
}

// mdnsEndpoint is the rule collection. The Open API (6.3 spec) serves the same
// path, but updates with PATCH (the web API uses PUT), and carries the Bonjour
// profile ids at the top level of the rule rather than inside `ap`.
func (c *Client) mdnsEndpoint(siteID string) endpoint {
	return c.endpoint(siteID, "/setting/service/mdns", "/setting/service/mdns")
}

// mdnsOpenAPIRule is a rule as the Open API reads and writes it. `osg` (rules
// by network, type 1) is not modelled; this client only manages type 0.
type mdnsOpenAPIRule struct {
	ID         string           `json:"id,omitempty"`
	Name       string           `json:"name"`
	Status     bool             `json:"status"`
	Type       int              `json:"type"`
	ProfileIDs []string         `json:"profileIds"`
	AP         mdnsOpenAPIAPCfg `json:"ap"`
}

type mdnsOpenAPIAPCfg struct {
	ServiceVlan string `json:"serviceVlan"`
	ClientVlan  string `json:"clientVlan"`
}

func (r mdnsOpenAPIRule) reflector() MDNSReflector {
	return MDNSReflector{
		ID: r.ID, Name: r.Name, Status: r.Status, Type: r.Type,
		AP: MDNSAPCfg{ProfileIDs: r.ProfileIDs, ServiceVlan: r.AP.ServiceVlan, ClientVlan: r.AP.ClientVlan},
	}
}

// mdnsBody is the create/update body for the endpoint's surface.
func mdnsBody(e endpoint, in *MDNSInput) any {
	if !e.open {
		return in
	}
	ids := in.AP.ProfileIDs
	if ids == nil {
		ids = []string{}
	}
	return mdnsOpenAPIRule{
		Name: in.Name, Status: in.Status, Type: in.Type, ProfileIDs: ids,
		AP: mdnsOpenAPIAPCfg{ServiceVlan: in.AP.ServiceVlan, ClientVlan: in.AP.ClientVlan},
	}
}

// ListMDNS returns all mDNS rules for a site.
func (c *Client) ListMDNS(ctx context.Context, siteID string) ([]MDNSReflector, error) {
	e := c.mdnsEndpoint(siteID)
	if !e.open {
		return listEndpoint[MDNSReflector](ctx, c, "mdns", e)
	}
	rules, err := listEndpoint[mdnsOpenAPIRule](ctx, c, "mdns", e)
	if err != nil {
		return nil, err
	}
	out := make([]MDNSReflector, 0, len(rules))
	for _, r := range rules {
		out = append(out, r.reflector())
	}
	return out, nil
}

// GetMDNS returns one mDNS rule by id.
func (c *Client) GetMDNS(ctx context.Context, siteID, id string) (*MDNSReflector, error) {
	rules, err := c.ListMDNS(ctx, siteID)
	if err != nil {
		return nil, err
	}
	for i := range rules {
		if rules[i].ID == id {
			return &rules[i], nil
		}
	}
	return nil, fmt.Errorf("mdns rule %q on site %q: %w", id, siteID, ErrNotFound)
}

// CreateMDNS creates a rule (null result → resolved by name).
func (c *Client) CreateMDNS(ctx context.Context, siteID string, in *MDNSInput) (*MDNSReflector, error) {
	e := c.mdnsEndpoint(siteID)
	if err := c.send(ctx, e, "POST", e.base, mdnsBody(e, in), nil); err != nil {
		return nil, fmt.Errorf("creating mdns rule: %w", err)
	}
	rules, err := c.ListMDNS(ctx, siteID)
	if err != nil {
		return nil, err
	}
	for i := range rules {
		if rules[i].Name == in.Name {
			return &rules[i], nil
		}
	}
	return nil, fmt.Errorf("mdns rule %q not found after create", in.Name)
}

// UpdateMDNS replaces a rule (PUT on the web API, PATCH on the Open API; both
// carry the whole rule).
func (c *Client) UpdateMDNS(ctx context.Context, siteID, id string, in *MDNSInput) (*MDNSReflector, error) {
	in.ID = id
	e := c.mdnsEndpoint(siteID)
	if err := c.send(ctx, e, e.pick("PUT", "PATCH"), e.item(id), mdnsBody(e, in), nil); err != nil {
		return nil, fmt.Errorf("updating mdns rule %q: %w", id, err)
	}
	return c.GetMDNS(ctx, siteID, id)
}

// DeleteMDNS removes a rule.
func (c *Client) DeleteMDNS(ctx context.Context, siteID, id string) error {
	e := c.mdnsEndpoint(siteID)
	if err := c.send(ctx, e, "DELETE", e.item(id), nil, nil); err != nil {
		return fmt.Errorf("deleting mdns rule %q: %w", id, err)
	}
	return nil
}
