// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"context"
	"fmt"
)

// LanDNS is a local ("LAN") DNS record. Field mappings verified against a live
// v6.2 controller (GET /sites/{id}/setting/lan/dns).
type LanDNS struct {
	ID            string   `json:"id"`
	Enable        bool     `json:"enable"`
	Name          string   `json:"name"`
	Domain        string   `json:"domain"`
	Type          int      `json:"type"`
	Aliases       []string `json:"aliases"`
	IPAddresses   []string `json:"ipAddresses"`
	IPv6Addresses []string `json:"ipv6Addresses"`
	LanNetworkIDs []string `json:"lanNetworkIds"` // must reference existing networks
	CustomTTL     bool     `json:"customTtl"`
}

// LanDNSInput is the create/update payload.
type LanDNSInput struct {
	Enable        bool     `json:"enable"`
	Name          string   `json:"name"`
	Domain        string   `json:"domain"`
	Type          int      `json:"type"`
	Aliases       []string `json:"aliases"`
	IPAddresses   []string `json:"ipAddresses"`
	IPv6Addresses []string `json:"ipv6Addresses"`
	LanNetworkIDs []string `json:"lanNetworkIds"`
	CustomTTL     bool     `json:"customTtl"`
}

// lanDNSEndpoint is the record collection. The Open API (6.3 spec) serves the
// same path, body and verbs as the web API: POST to create, PATCH /{id} to
// update, DELETE /{id}.
func (c *Client) lanDNSEndpoint(siteID string) endpoint {
	return c.endpoint(siteID, "/setting/lan/dns", "/setting/lan/dns")
}

// ListLanDNS returns all LAN DNS records for a site.
func (c *Client) ListLanDNS(ctx context.Context, siteID string) ([]LanDNS, error) {
	return listEndpoint[LanDNS](ctx, c, "lan dns", c.lanDNSEndpoint(siteID))
}

// GetLanDNS returns a single LAN DNS record by id (filters the list endpoint).
func (c *Client) GetLanDNS(ctx context.Context, siteID, id string) (*LanDNS, error) {
	recs, err := c.ListLanDNS(ctx, siteID)
	if err != nil {
		return nil, err
	}
	for i := range recs {
		if recs[i].ID == id {
			return &recs[i], nil
		}
	}
	return nil, fmt.Errorf("lan dns %q on site %q: %w", id, siteID, ErrNotFound)
}

// CreateLanDNS creates a record. The controller returns an empty result on
// create, so the new record is resolved by name.
func (c *Client) CreateLanDNS(ctx context.Context, siteID string, in *LanDNSInput) (*LanDNS, error) {
	e := c.lanDNSEndpoint(siteID)
	if err := c.send(ctx, e, "POST", e.base, in, nil); err != nil {
		return nil, fmt.Errorf("creating lan dns: %w", err)
	}
	recs, err := c.ListLanDNS(ctx, siteID)
	if err != nil {
		return nil, err
	}
	for i := range recs {
		if recs[i].Name == in.Name {
			return &recs[i], nil
		}
	}
	return nil, fmt.Errorf("lan dns %q not found after create", in.Name)
}

// UpdateLanDNS patches a record.
func (c *Client) UpdateLanDNS(ctx context.Context, siteID, id string, in *LanDNSInput) (*LanDNS, error) {
	e := c.lanDNSEndpoint(siteID)
	if err := c.send(ctx, e, "PATCH", e.item(id), in, nil); err != nil {
		return nil, fmt.Errorf("updating lan dns %q: %w", id, err)
	}
	return c.GetLanDNS(ctx, siteID, id)
}

// DeleteLanDNS removes a record.
func (c *Client) DeleteLanDNS(ctx context.Context, siteID, id string) error {
	e := c.lanDNSEndpoint(siteID)
	if err := c.send(ctx, e, "DELETE", e.item(id), nil, nil); err != nil {
		return fmt.Errorf("deleting lan dns %q: %w", id, err)
	}
	return nil
}
