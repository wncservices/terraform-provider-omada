// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccNetworkResourceDHCPGatewayAndDNS(t *testing.T) {
	srv := newMockController(t)
	config := func(extra string) string {
		return testProviderConfig(srv.URL) + `
resource "omada_network" "this" {
  name           = "Example-LAN"
  vlan_id        = 30
  purpose        = "vlan"
  dhcp_enabled   = true
` + extra + `
}`
	}
	stored := func(want map[string]any) resource.TestCheckFunc {
		return func(*terraform.State) error {
			for _, n := range rawStore(t, srv.URL, "lanNetworks") {
				if n["name"] != "Example-LAN" {
					continue
				}
				dhcp, _ := n["dhcpSettings"].(map[string]any)
				for k, v := range want {
					if dhcp[k] != v {
						return fmt.Errorf("dhcpSettings.%s = %v, want %v", k, dhcp[k], v)
					}
				}
				return nil
			}
			return fmt.Errorf("network not found in the mock")
		}
	}
	empty := resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config(`
  dhcp_gateway       = "192.0.2.254"
  dhcp_dns_mode      = "manual"
  dhcp_primary_dns   = "198.51.100.1"
  dhcp_secondary_dns = "198.51.100.2"`),
				ConfigPlanChecks: empty,
				Check:            stored(map[string]any{"gateway": "192.0.2.254", "dhcpns": "manual", "priDns": "198.51.100.1", "sndDns": "198.51.100.2"}),
			},
			{ // omitting the gateway keeps it
				Config:           config(""),
				ConfigPlanChecks: empty,
				Check:            stored(map[string]any{"gateway": "192.0.2.254"}),
			},
			{ // a DNS server cannot be cleared, so say so instead of ignoring it
				Config:      config(`  dhcp_secondary_dns = ""`),
				ExpectError: regexp.MustCompile(`string length must be at least 1`),
			},
			{ // "" removes the key
				Config:           config(`  dhcp_gateway = ""`),
				ConfigPlanChecks: empty,
				Check:            stored(map[string]any{"gateway": nil}),
			},
		},
	})
}
