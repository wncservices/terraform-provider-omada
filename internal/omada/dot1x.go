// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
)

// Which switch ports enforce 802.1X is part of the site's 802.1X document, but
// only as a write: GET /setting/dot1x does not return it, and a PATCH replaces
// it as a whole. A switch left out of `switches`, or an absent `switches`, has
// every port cleared. The current selection is read from
// /setting/dot1x/candidates, which reports an authType per port.
//
// Verified against a 6.4.0.53 software controller.
const (
	dot1xAuthNone    = 0
	dot1xAuthDot1X   = 1
	dot1xAuthMABOnly = 2
	dot1xAuthHybrid  = 3 // 802.1X, then MAC authentication
)

// Dot1XSwitchPorts is one switch's enforced ports, by authentication method.
type Dot1XSwitchPorts struct {
	Dot1X   []int
	MABOnly []int
	Hybrid  []int
}

type dot1xCandidate struct {
	MAC   string `json:"mac"`
	Type  string `json:"type"`
	Ports []struct {
		Port     int `json:"port"`
		AuthType int `json:"authType"`
	} `json:"ports"`
}

// ListDot1XPorts returns the selection of every switch that can enforce 802.1X,
// including switches with nothing selected, keyed by normalised MAC.
func (c *Client) ListDot1XPorts(ctx context.Context, siteID string) (map[string]Dot1XSwitchPorts, error) {
	var raw json.RawMessage
	path := pageURL(fmt.Sprintf("/sites/%s/setting/dot1x/candidates", siteID), 1, listPageSize)
	if err := c.Do(ctx, http.MethodGet, path, nil, &raw); err != nil {
		return nil, fmt.Errorf("listing 802.1X ports: %w", err)
	}
	var switches []dot1xCandidate
	if err := json.Unmarshal(raw, &switches); err != nil {
		var page PaginatedResult
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("decoding 802.1X ports: %w", err)
		}
		if err := json.Unmarshal(page.Data, &switches); err != nil {
			return nil, fmt.Errorf("decoding 802.1X ports: %w", err)
		}
		if page.TotalRows > len(switches) {
			return nil, fmt.Errorf("802.1X ports span more than one page (%d switches), which is not supported", page.TotalRows)
		}
	}
	if len(switches) >= listPageSize {
		return nil, fmt.Errorf("%d or more switches, which is not supported", listPageSize)
	}
	out := make(map[string]Dot1XSwitchPorts, len(switches))
	for _, sw := range switches {
		if sw.Type != "switch" {
			return nil, fmt.Errorf("switch %s is of type %q; only standalone switches are supported", sw.MAC, sw.Type)
		}
		sel := Dot1XSwitchPorts{Dot1X: []int{}, MABOnly: []int{}, Hybrid: []int{}}
		for _, p := range sw.Ports {
			switch p.AuthType {
			case dot1xAuthNone:
			case dot1xAuthDot1X:
				sel.Dot1X = append(sel.Dot1X, p.Port)
			case dot1xAuthMABOnly:
				sel.MABOnly = append(sel.MABOnly, p.Port)
			case dot1xAuthHybrid:
				sel.Hybrid = append(sel.Hybrid, p.Port)
			default:
				return nil, fmt.Errorf("switch %s port %d reports unknown authType %d", sw.MAC, p.Port, p.AuthType)
			}
		}
		out[NormalizeMAC(sw.MAC)] = sel
	}
	return out, nil
}

func dot1xSwitchesPayload(sel map[string]Dot1XSwitchPorts) []any {
	macs := make([]string, 0, len(sel))
	for mac := range sel {
		macs = append(macs, mac)
	}
	slices.Sort(macs)
	out := make([]any, 0, len(macs))
	for _, mac := range macs {
		s := sel[mac]
		out = append(out, map[string]any{
			"mac": mac, "type": "switch", "selected": true,
			"dot1xPorts":         append([]int{}, s.Dot1X...),
			"singleMabAuthPorts": append([]int{}, s.MABOnly...),
			"mabPorts":           append([]int{}, s.Hybrid...),
		})
	}
	return out
}

// keepDot1XPorts carries the current selection into an update of the document's
// other settings. A controller that does not serve the candidates list cannot
// report a selection to carry over; the update goes ahead without one there, so
// that omada_dot1x keeps working on it.
func keepDot1XPorts(ctx context.Context, c *Client, siteID string, body map[string]any) error {
	if _, ok := body["switches"]; ok {
		return nil
	}
	cur, err := c.ListDot1XPorts(ctx, siteID)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Code == errUnsupportedPath {
		return nil
	}
	if err != nil {
		return err
	}
	body["switches"] = dot1xSwitchesPayload(cur)
	return nil
}

// SetDot1XPorts replaces the selection. sel must name every switch ListDot1XPorts
// reports, because one left out would be cleared.
func (c *Client) SetDot1XPorts(ctx context.Context, siteID string, sel map[string]Dot1XSwitchPorts) error {
	cur, err := c.ListDot1XPorts(ctx, siteID)
	if err != nil {
		return err
	}
	for mac := range cur {
		if _, ok := sel[mac]; !ok {
			return fmt.Errorf("switch %s is not listed: list every switch, with empty port sets for one that enforces nothing", mac)
		}
	}
	for mac := range sel {
		if _, ok := cur[mac]; !ok {
			return fmt.Errorf("the site has no 802.1X capable switch %s", mac)
		}
	}
	return c.UpdateSetting(ctx, siteID, Dot1XSetting, map[string]any{"switches": dot1xSwitchesPayload(sel)})
}
