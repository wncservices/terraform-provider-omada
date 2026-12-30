// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccDHCPReservationResource drives create → import → update.
//
// Two controller behaviours are the real subject here. The item path is keyed
// on the MAC rather than the id — and the controller answers 0 for a key that
// matched nothing, so a provider keyed on the id would appear to work while
// silently doing nothing. And MACs are normalised, so config written with
// colons must not diff against the controller's dash-separated form.
func TestAccDHCPReservationResource(t *testing.T) {
	testAccDHCPReservationResource(t, testProviderConfig)
}

// TestAccDHCPReservationResourceOpenAPI runs the same steps with prefer_openapi, against a mock whose
// web-API route for the resource is blocked, so every call must have gone
// through the Open API.
func TestAccDHCPReservationResourceOpenAPI(t *testing.T) {
	testAccDHCPReservationResource(t, testProviderConfigPreferOpenAPI, withOpenAPIStrict())
}

func testAccDHCPReservationResource(t *testing.T, providerConfig func(string) string, opts ...mockOption) {
	srv := newMockController(t, opts...)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig(srv.URL) + `
resource "omada_dhcp_reservation" "nas" {
  network_id = "net-1"
  mac        = "00:11:32:be:7f:73"
  ip         = "10.10.20.50"
  name       = "Moria"
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("omada_dhcp_reservation.nas", "id"),
					// Written with colons: the practitioner's spelling is kept,
					// while the controller stores the dash form. Neither diffs.
					resource.TestCheckResourceAttr("omada_dhcp_reservation.nas", "mac", "00:11:32:be:7f:73"),
					resource.TestCheckResourceAttr("omada_dhcp_reservation.nas", "ip", "10.10.20.50"),
					resource.TestCheckResourceAttr("omada_dhcp_reservation.nas", "name", "Moria"),
					resource.TestCheckResourceAttr("omada_dhcp_reservation.nas", "enable", "true"),
					// Controller-forced, reported not managed.
					resource.TestCheckResourceAttr("omada_dhcp_reservation.nas", "export_to_ip_mac_binding", "true"),
					resource.TestCheckResourceAttr("omada_dhcp_reservation.nas", "site_id", "site-1"),
				),
			},
			{
				ResourceName:      "omada_dhcp_reservation.nas",
				ImportState:       true,
				ImportStateId:     "00-11-32-BE-7F-73",
				ImportStateVerify: true,
				// ImportStateVerify compares raw strings, and the imported value
				// is the same MAC in the controller's dash spelling, so it would
				// flag a difference that is only formatting. The two steps below
				// prove that this difference plans nothing.
				ImportStateVerifyIgnore: []string{"mac"},
			},
			{
				// Forget the reservation without deleting it, so the next step
				// imports it the way a practitioner adopting an existing
				// reservation would.
				Config: providerConfig(srv.URL) + `
removed {
  from = omada_dhcp_reservation.nas
  lifecycle {
    destroy = false
  }
}`,
			},
			{
				// Import for real this time, so `mac` in state holds the
				// controller's spelling while the config keeps its own.
				Config: providerConfig(srv.URL) + `
resource "omada_dhcp_reservation" "nas" {
  network_id = "net-1"
  mac        = "00:11:32:be:7f:73"
  ip         = "10.10.20.50"
  name       = "Moria"
}`,
				ResourceName:       "omada_dhcp_reservation.nas",
				ImportState:        true,
				ImportStateId:      "00-11-32-BE-7F-73",
				ImportStatePersist: true,
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if got := states[0].Attributes["mac"]; got != "00-11-32-BE-7F-73" {
						return fmt.Errorf("imported mac = %q, want the controller's spelling", got)
					}
					return nil
				},
			},
			{
				// Right after import, config in lower-case colon spelling must
				// plan nothing: not a replacement, and not an in-place re-spelling
				// either. Semantic equality alone does not cover this, because
				// the framework applies it only to values a provider writes
				// during read or apply, never to config compared with state.
				Config: providerConfig(srv.URL) + `
resource "omada_dhcp_reservation" "nas" {
  network_id = "net-1"
  mac        = "00:11:32:be:7f:73"
  ip         = "10.10.20.50"
  name       = "Moria"
}`,
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
			{
				Config: providerConfig(srv.URL) + `
resource "omada_dhcp_reservation" "nas" {
  network_id = "net-1"
  mac        = "00:11:32:be:7f:73"
  ip         = "10.10.20.51"
  name       = "Moria (moved)"
  enable     = false
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omada_dhcp_reservation.nas", "ip", "10.10.20.51"),
					resource.TestCheckResourceAttr("omada_dhcp_reservation.nas", "name", "Moria (moved)"),
					resource.TestCheckResourceAttr("omada_dhcp_reservation.nas", "enable", "false"),
				),
			},
		},
	})
}
