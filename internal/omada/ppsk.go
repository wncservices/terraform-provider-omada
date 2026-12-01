// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// PPSK profiles (Settings -> Profiles -> PPSK) hold the per-user keys of a
// "PPSK without RADIUS" SSID: one SSID, many passphrases, each optionally
// bound to its own VLAN and client MAC.
//
// They are managed through the Open API (§2.7), because that is the only
// documented surface for them. From TP-Link's published Open API spec:
//
//	GET    /openapi/v1/{cid}/sites/{site}/ppsk-profiles        list (bare array, no paging)
//	POST   /openapi/v2/{cid}/sites/{site}/ppsk-profile         create -> {id}
//	GET    /openapi/v1/{cid}/sites/{site}/ppsk-profile/{id}    detail
//	POST   /openapi/v1/{cid}/sites/{site}/ppsk-profile/{id}    modify (POST, not PATCH)
//	DELETE /openapi/v1/{cid}/sites/{site}/ppsk-profile/{id}    delete
//
// The list GET is confirmed on a 6.x controller; the rest is provisional
// (from the spec, not yet exercised on hardware). The collection DELETE on
// /ppsk-profiles removes every profile on the site and is deliberately unused.
//
// Two things shape this file, both from the spec:
//
//   - The detail GET returns every entry's `psk` in **plaintext**. Like the WiFi
//     psk and RADIUS secrets (DESIGN.md §2.6) it is stripped before decoding and
//     never handed to the provider.
//   - Modify **replaces** the whole profile, entries included. An entry whose
//     key the caller does not re-supply gets the key it already has, matched by
//     entry name (names are the entries' identity: the API's own delete-psk call
//     takes a list of names).

const ppskKeyField = "psk"

// ppskReadOnlyKeys are returned by the detail GET but are not part of the
// modify body.
var ppskReadOnlyKeys = []string{"id", "ssid", "resource"}

// PPSKEntry is one key of a profile, without the key itself.
type PPSKEntry struct {
	Name string `json:"name"`
	VLAN int    `json:"vlan,omitempty"` // 0 = untagged (lands on the SSID's network)
	MAC  string `json:"mac,omitempty"`  // bound client, AA-BB-CC-00-11-22; "" = any
}

// PPSKEntryInput is an entry to write. An empty Key on update keeps the key the
// entry of that name already has.
type PPSKEntryInput struct {
	PPSKEntry
	Key string
}

// PPSKProfile is the read-side view. It deliberately has no key field.
type PPSKProfile struct {
	ID      string      `json:"id"`
	Name    string      `json:"profileName"`
	Entries []PPSKEntry `json:"ppsk"`
	SSIDs   []string    `json:"ssid"`
}

func (c *Client) ppskPath(siteID, id string) string {
	return c.OpenAPIPath(siteID, "/ppsk-profile/"+id)
}

// rawPPSKProfile fetches one profile as a raw map, keys included. Callers must
// not let the result leave this package.
func (c *Client) rawPPSKProfile(ctx context.Context, siteID, id string) (map[string]any, error) {
	var out map[string]any
	if err := c.DoOpenAPI(ctx, http.MethodGet, c.ppskPath(siteID, id), nil, &out); err != nil {
		return nil, fmt.Errorf("reading ppsk profile %q: %w", id, err)
	}
	return out, nil
}

// ErrPPSKProfileNotFound means the profile is not on the site any more.
var ErrPPSKProfileNotFound = errors.New("ppsk profile not found")

// GetPPSKProfile returns one profile, without keys. A profile missing from the
// site's list is ErrPPSKProfileNotFound, so a transient detail failure is not
// mistaken for a deletion.
func (c *Client) GetPPSKProfile(ctx context.Context, siteID, id string) (*PPSKProfile, error) {
	raw, err := c.rawPPSKProfile(ctx, siteID, id)
	if err != nil {
		var brief []struct {
			ID string `json:"id"`
		}
		if lerr := c.DoOpenAPI(ctx, http.MethodGet, c.OpenAPIPath(siteID, "/ppsk-profiles"), nil, &brief); lerr != nil {
			return nil, err
		}
		for _, b := range brief {
			if b.ID == id {
				return nil, err
			}
		}
		return nil, ErrPPSKProfileNotFound
	}
	entries, _ := raw["ppsk"].([]any)
	for _, e := range entries {
		if m, ok := e.(map[string]any); ok {
			delete(m, ppskKeyField)
		}
	}
	buf, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("re-encoding ppsk profile: %w", err)
	}
	var p PPSKProfile
	if err := json.Unmarshal(buf, &p); err != nil {
		return nil, fmt.Errorf("decoding ppsk profile: %w", err)
	}
	if p.ID == "" {
		p.ID = id
	}
	return &p, nil
}

// ppskEntries renders entries in the controller's shape. keys holds the keys
// already on the controller, by entry name, for entries given without one.
func ppskEntries(entries []PPSKEntryInput, keys map[string]string) ([]any, error) {
	out := make([]any, 0, len(entries))
	for _, e := range entries {
		key := e.Key
		if key == "" {
			key = keys[e.Name]
		}
		if key == "" {
			return nil, fmt.Errorf("ppsk entry %q has no key: a new entry needs one", e.Name)
		}
		m := map[string]any{"name": e.Name, ppskKeyField: key}
		if e.VLAN != 0 {
			m["vlan"] = e.VLAN
		}
		if e.MAC != "" {
			m["mac"] = e.MAC
		}
		out = append(out, m)
	}
	return out, nil
}

// CreatePPSKProfile creates a profile with the given entries, each of which
// must carry a key, and returns its id.
func (c *Client) CreatePPSKProfile(ctx context.Context, siteID, name string, entries []PPSKEntryInput) (string, error) {
	list, err := ppskEntries(entries, nil)
	if err != nil {
		return "", err
	}
	body := map[string]any{"profileName": name, "autoCreatePsks": false, "ppsk": list}
	var out struct {
		ID string `json:"id"`
	}
	if err := c.DoOpenAPI(ctx, http.MethodPost, c.OpenAPIPathVersion(2, siteID, "/ppsk-profile"), body, &out); err != nil {
		return "", fmt.Errorf("creating ppsk profile: %w", err)
	}
	if out.ID == "" {
		return "", fmt.Errorf("created ppsk profile %q but the controller returned no id", name)
	}
	return out.ID, nil
}

// UpdatePPSKProfile read-modify-writes a profile. Settings the provider does
// not model (expiration, rate limit) survive, and an entry given without a key
// keeps the key its namesake already has.
func (c *Client) UpdatePPSKProfile(ctx context.Context, siteID, id, name string, entries []PPSKEntryInput) error {
	cur, err := c.rawPPSKProfile(ctx, siteID, id)
	if err != nil {
		return err
	}
	keys := map[string]string{}
	existing, _ := cur["ppsk"].([]any)
	for _, e := range existing {
		if m, ok := e.(map[string]any); ok {
			n, _ := m["name"].(string)
			k, _ := m[ppskKeyField].(string)
			keys[n] = k
		}
	}
	list, err := ppskEntries(entries, keys)
	if err != nil {
		return err
	}
	for _, k := range ppskReadOnlyKeys {
		delete(cur, k)
	}
	cur["profileName"] = name
	cur["ppsk"] = list
	if err := c.DoOpenAPI(ctx, http.MethodPost, c.ppskPath(siteID, id), cur, nil); err != nil {
		return fmt.Errorf("updating ppsk profile %q: %w", id, err)
	}
	return nil
}

// DeletePPSKProfile removes one profile.
func (c *Client) DeletePPSKProfile(ctx context.Context, siteID, id string) error {
	if err := c.DoOpenAPI(ctx, http.MethodDelete, c.ppskPath(siteID, id), nil, nil); err != nil {
		return fmt.Errorf("deleting ppsk profile %q: %w", id, err)
	}
	return nil
}
