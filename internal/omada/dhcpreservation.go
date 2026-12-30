// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// DHCP reservations (Settings -> Services -> DHCP Reservation) pin a client to
// a fixed address.
//
// The item path is keyed on the **MAC address**, not on the object's `id`:
//
//	PUT    /setting/service/dhcp/{mac}
//	DELETE /setting/service/dhcp/{mac}
//
// That is easy to get wrong in a way the API will not tell you about, because
// **a request against an unknown key still answers `errorCode: 0`**. Deleting
// by `id` therefore looks like it worked and silently does nothing. Everything
// here keys on the MAC for that reason; callers must not substitute the id.
//
// The controller also forces `exportToIpMacBinding` to true regardless of what
// is sent, so it is read-only as far as this client is concerned and never
// written.

// DHCPReservation is a static DHCP assignment.
type DHCPReservation struct {
	ID     string `json:"id,omitempty"`
	NetID  string `json:"netId"`
	MAC    string `json:"mac"`
	IP     string `json:"ip"`
	Status bool   `json:"status"`
	Name   string `json:"name"`

	// Options are per-reservation DHCP options, preserved as-is.
	Options []any `json:"options"`

	// Read-only. The controller sets this itself; it is never sent.
	ExportToIPMacBinding bool `json:"-"`

	// description is the free-text field this client does not model, kept
	// only so an Open API update can send it back unchanged.
	description string

	// Derived, read-only display fields.
	NetName    string `json:"netName,omitempty"`
	ClientName string `json:"clientName,omitempty"`
}

// dhcpReservationRaw mirrors the wire shape for reads, including the derived
// keys that must never be written back.
type dhcpReservationRaw struct {
	DHCPReservation
	ExportFlag bool `json:"exportToIpMacBinding"`

	// Description is the Open API's name for the reservation's label.
	Description string `json:"description"`
}

// NormalizeMAC renders a MAC the way the controller stores it: upper-case, dash
// separated. Accepting colon- or dot-separated input and normalising here stops
// a cosmetic formatting difference showing up as a permanent diff.
func NormalizeMAC(mac string) string {
	r := strings.NewReplacer(":", "-", ".", "-", " ", "")
	return strings.ToUpper(r.Replace(strings.TrimSpace(mac)))
}

// dhcpReservationEndpoint is the reservation collection. The Open API (6.3
// spec) serves the same path, still keyed on the MAC, but updates with PATCH
// (the web API refuses PATCH and takes PUT).
//
// The reservation's `name` is not the reservation's own: it is the *client's*
// display name (on every live reservation it equals `clientName`, and is the
// MAC until the client is named). The web API renames the client when a
// reservation is written with a `name`. The Open API ignores `name` in the
// reservation body, so a name change there is a second call,
// `PATCH /clients/{mac}/name`. `description` is a separate free-text field that
// this client does not model; on the Open API it is read back and re-sent so an
// update does not blank it. All confirmed live on a 6.3 controller against a
// throwaway reservation.
func (c *Client) dhcpReservationEndpoint(siteID string) endpoint {
	return c.endpoint(siteID, "/setting/service/dhcp", "/setting/service/dhcp")
}

// dhcpReservationOpenAPIBody is the Open API create/update body.
type dhcpReservationOpenAPIBody struct {
	NetID       string `json:"netId"`
	MAC         string `json:"mac"`
	IP          string `json:"ip"`
	Options     []any  `json:"options"`
	Description string `json:"description"`
	Status      bool   `json:"status"`
}

// dhcpReservationBody is the request body for the endpoint's surface.
// description only matters on the Open API, where it is carried over.
func dhcpReservationBody(e endpoint, d DHCPReservation, description string) any {
	if !e.open {
		return d
	}
	return dhcpReservationOpenAPIBody{
		NetID: d.NetID, MAC: d.MAC, IP: d.IP, Options: d.Options, Description: description, Status: d.Status,
	}
}

// renameDHCPClient sets the client name a reservation reports as its `name`,
// via the Open API's client endpoint. A no-op when no name is wanted or the
// client already has it.
func (c *Client) renameDHCPClient(ctx context.Context, siteID, mac, want, have string) error {
	if want == "" || want == have {
		return nil
	}
	path := c.OpenAPIPath(siteID, "/clients/"+NormalizeMAC(mac)+"/name")
	if err := c.DoOpenAPI(ctx, http.MethodPatch, path, map[string]string{"name": want}, nil); err != nil {
		return fmt.Errorf("naming dhcp reservation client %s: %w", NormalizeMAC(mac), err)
	}
	return nil
}

// ListDHCPReservations returns every reservation on the site.
func (c *Client) ListDHCPReservations(ctx context.Context, siteID string) ([]DHCPReservation, error) {
	e := c.dhcpReservationEndpoint(siteID)
	raws, err := listEndpoint[dhcpReservationRaw](ctx, c, "dhcp reservations", e)
	if err != nil {
		return nil, err
	}
	out := make([]DHCPReservation, 0, len(raws))
	for _, r := range raws {
		item := r.DHCPReservation
		item.description = r.Description
		item.ExportToIPMacBinding = r.ExportFlag
		item.MAC = NormalizeMAC(item.MAC)
		out = append(out, item)
	}
	return out, nil
}

// GetDHCPReservationByMAC returns the reservation for a MAC. The MAC is the
// object's real key — see the note at the top of this file.
func (c *Client) GetDHCPReservationByMAC(ctx context.Context, siteID, mac string) (*DHCPReservation, error) {
	want := NormalizeMAC(mac)
	items, err := c.ListDHCPReservations(ctx, siteID)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].MAC == want {
			return &items[i], nil
		}
	}
	return nil, fmt.Errorf("dhcp reservation for %q: %w", want, ErrNotFound)
}

// CreateDHCPReservation adds a reservation. The controller answers with the new
// id, but this resolves the stored object by MAC so the caller always gets the
// canonical values back. A reservation returned together with an error was
// created but could not be named.
func (c *Client) CreateDHCPReservation(ctx context.Context, siteID string, d DHCPReservation) (*DHCPReservation, error) {
	d.ID = ""
	d.MAC = NormalizeMAC(d.MAC)
	if d.Options == nil {
		d.Options = []any{}
	}
	e := c.dhcpReservationEndpoint(siteID)
	if err := c.send(ctx, e, http.MethodPost, e.base, dhcpReservationBody(e, d, ""), nil); err != nil {
		return nil, fmt.Errorf("creating dhcp reservation: %w", err)
	}
	got, err := c.GetDHCPReservationByMAC(ctx, siteID, d.MAC)
	if err != nil || !e.open || d.Name == got.Name {
		return got, err
	}
	if err := c.renameDHCPClient(ctx, siteID, d.MAC, d.Name, got.Name); err != nil {
		return got, err // it exists, so the caller must still record it
	}
	named, err := c.GetDHCPReservationByMAC(ctx, siteID, d.MAC)
	if err != nil {
		return got, err
	}
	return named, nil
}

// UpdateDHCPReservation updates the reservation keyed by mac. The key is the
// MAC on both surfaces; an id in the path is accepted-but-ignored. The verb is
// PUT on the web API (which rejects PATCH) and PATCH on the Open API.
func (c *Client) UpdateDHCPReservation(ctx context.Context, siteID, mac string, d DHCPReservation) error {
	key := NormalizeMAC(mac)
	d.ID = ""
	d.MAC = NormalizeMAC(d.MAC)
	if d.Options == nil {
		d.Options = []any{}
	}
	e := c.dhcpReservationEndpoint(siteID)
	if !e.open {
		if err := c.send(ctx, e, http.MethodPut, e.item(key), d, nil); err != nil {
			return fmt.Errorf("updating dhcp reservation: %w", err)
		}
		return nil
	}

	// Open API: carry the unmodelled description over, then rename the client
	// separately if the name changed.
	cur, err := c.GetDHCPReservationByMAC(ctx, siteID, key)
	if err != nil {
		return fmt.Errorf("updating dhcp reservation: %w", err)
	}
	if err := c.send(ctx, e, http.MethodPatch, e.item(key), dhcpReservationBody(e, d, cur.description), nil); err != nil {
		return fmt.Errorf("updating dhcp reservation: %w", err)
	}
	return c.renameDHCPClient(ctx, siteID, d.MAC, d.Name, cur.Name)
}

// DeleteDHCPReservation removes the reservation for a MAC.
//
// The controller answers 0 even when nothing matched, so a successful call is
// not evidence the object existed; callers that care must re-read the list.
func (c *Client) DeleteDHCPReservation(ctx context.Context, siteID, mac string) error {
	e := c.dhcpReservationEndpoint(siteID)
	if err := c.send(ctx, e, http.MethodDelete, e.item(NormalizeMAC(mac)), nil, nil); err != nil {
		return fmt.Errorf("deleting dhcp reservation: %w", err)
	}
	return nil
}
