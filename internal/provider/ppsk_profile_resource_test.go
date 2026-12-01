// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccPPSKProfileResource drives create → import → update of
// omada_ppsk_profile, plus a security=4 omada_wireless_network that uses it.
//
// The properties under test are the write-only keys: each must reach the
// controller, never appear in state, survive an update that does not
// re-supply it (the controller replaces the whole profile on modify), and be
// re-sent only when its key_revision changes.
func TestAccPPSKProfileResource(t *testing.T) {
	srv := newMockController(t)

	checkKeys := func(want map[string]string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			for _, p := range rawStore(t, srv.URL, "ppsk") {
				got := map[string]string{}
				list, _ := p["ppsk"].([]any)
				for _, e := range list {
					m, _ := e.(map[string]any)
					n, _ := m["name"].(string)
					got[n], _ = m["psk"].(string)
				}
				if fmt.Sprint(got) != fmt.Sprint(want) {
					return fmt.Errorf("stored keys = %v, want %v", got, want)
				}
				return nil
			}
			return fmt.Errorf("no ppsk profile stored")
		}
	}
	checkSSID := func(*terraform.State) error {
		for _, s := range rawStore(t, srv.URL, "ssids") {
			pp, _ := s["ppskSetting"].(map[string]any)
			if id, _ := pp["ppskProfileId"].(string); id != "ppsk-1" {
				return fmt.Errorf("ssid ppskSetting.ppskProfileId = %q, want ppsk-1", id)
			}
		}
		return nil
	}
	noLeak := checkSecretsAbsentFromState(t, "students-key-1", "alice-key-0001", "alice-key-0002", "bob-key-00001", "never-sent-key")

	config := func(body string) string { return testProviderConfigOpenAPI(srv.URL) + body }

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config(`
resource "omada_ppsk_profile" "den" {
  name = "den"

  entry {
    name = "students"
    key  = "students-key-1"
  }
  entry {
    name         = "alice"
    key          = "alice-key-0001"
    key_revision = 1
    vlan_id      = 106
    mac          = "AA-BB-CC-00-11-22"
  }
}

resource "omada_wireless_network" "den" {
  wlan_group_id   = "wlan-1"
  name            = "den"
  band            = 3
  security        = 4
  ppsk_profile_id = omada_ppsk_profile.den.id
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omada_ppsk_profile.den", "id", "ppsk-1"),
					resource.TestCheckResourceAttr("omada_ppsk_profile.den", "entry.#", "2"),
					resource.TestCheckNoResourceAttr("omada_ppsk_profile.den", "entry.0.vlan_id"),
					resource.TestCheckResourceAttr("omada_ppsk_profile.den", "entry.1.vlan_id", "106"),
					resource.TestCheckResourceAttr("omada_ppsk_profile.den", "entry.1.mac", "AA-BB-CC-00-11-22"),
					resource.TestCheckResourceAttr("omada_wireless_network.den", "security", "4"),
					resource.TestCheckResourceAttr("omada_wireless_network.den", "ppsk_profile_id", "ppsk-1"),
					// The WPA-Personal default (WPA2/WPA3) is refused for PPSK.
					resource.TestCheckResourceAttr("omada_wireless_network.den", "psk_version", "2"),
					checkKeys(map[string]string{"students": "students-key-1", "alice": "alice-key-0001"}),
					checkSSID,
					noLeak,
				),
			},
			{
				ResourceName:      "omada_ppsk_profile.den",
				ImportState:       true,
				ImportStateVerify: true,
				// Keys are never read back; revisions live only in state.
				ImportStateVerifyIgnore: []string{"entry.0.key", "entry.1.key", "entry.1.key_revision"},
			},
			{
				// Rename; students omits its key (kept), alice's revision bumps
				// (rotated), bob is new.
				Config: config(`
resource "omada_ppsk_profile" "den" {
  name = "den-staff"

  entry {
    name = "students"
  }
  entry {
    name         = "alice"
    key          = "alice-key-0002"
    key_revision = 2
    vlan_id      = 106
  }
  entry {
    name    = "bob"
    key     = "bob-key-00001"
    vlan_id = 106
  }
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omada_ppsk_profile.den", "name", "den-staff"),
					resource.TestCheckResourceAttr("omada_ppsk_profile.den", "entry.#", "3"),
					resource.TestCheckNoResourceAttr("omada_ppsk_profile.den", "entry.1.mac"),
					resource.TestCheckResourceAttr("omada_ppsk_profile.den", "entry.2.name", "bob"),
					checkKeys(map[string]string{"students": "students-key-1", "alice": "alice-key-0002", "bob": "bob-key-00001"}),
					noLeak,
				),
			},
			{
				// Same revision: a different key in config is not sent.
				Config: config(`
resource "omada_ppsk_profile" "den" {
  name = "den-staff"

  entry {
    name = "students"
  }
  entry {
    name         = "alice"
    key          = "never-sent-key"
    key_revision = 2
    vlan_id      = 106
  }
  entry {
    name    = "bob"
    vlan_id = 107
  }
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omada_ppsk_profile.den", "entry.2.vlan_id", "107"),
					checkKeys(map[string]string{"students": "students-key-1", "alice": "alice-key-0002", "bob": "bob-key-00001"}),
					noLeak,
				),
			},
			{
				Config: config(`
resource "omada_ppsk_profile" "den" {
  name = "den-staff"

  entry {
    name = "students"
  }
  entry {
    name = "carol"
  }
}`),
				ExpectError: regexp.MustCompile(`Missing key for new entry`),
			},
			{
				Config: config(`
resource "omada_wireless_network" "bare" {
  wlan_group_id = "wlan-1"
  name          = "bare"
  security      = 4
}`),
				ExpectError: regexp.MustCompile(`Missing ppsk_profile_id`),
			},
		},
	})
}
