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

func checkStoredWPA(t *testing.T, srvURL string, want map[string]any) resource.TestCheckFunc {
	return func(*terraform.State) error {
		for _, s := range rawStore(t, srvURL, "ssids") {
			wpa, _ := s["wpaSetting"].(map[string]any)
			if want == nil {
				if wpa != nil {
					return fmt.Errorf("wpaSetting left behind: %v", wpa)
				}
				continue
			}
			for k, v := range want {
				if wpa[k] != v {
					return fmt.Errorf("wpaSetting.%s = %v, want %v", k, wpa[k], v)
				}
			}
		}
		return nil
	}
}

func enterpriseSSID(srvURL, body string) string {
	return testProviderConfig(srvURL) + `
resource "omada_wireless_network" "corp" {
  wlan_group_id = "grp-default"
  name          = "Example-Corp"
` + body + `
}`
}

func TestAccWirelessNetworkResourceEnterprise(t *testing.T) {
	srv := newMockController(t)
	const ent = `
  security          = 2
  radius_profile_id = "radius-1"`

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: enterpriseSSID(srv.URL, ent),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omada_wireless_network.corp", "enterprise_version", "2"),
					resource.TestCheckResourceAttr("omada_wireless_network.corp", "enterprise_encryption", "3"),
					checkStoredWPA(t, srv.URL, map[string]any{"radiusProfileId": "radius-1", "versionEnt": float64(2), "gikRekeyEnable": false}),
				),
			},
			{
				ResourceName:            "omada_wireless_network.corp",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"psk"},
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs := s.RootModule().Resources["omada_wireless_network.corp"]
					return fmt.Sprintf("%s/%s", rs.Primary.Attributes["wlan_group_id"], rs.Primary.Attributes["id"]), nil
				},
			},
			{ // an unrelated update keeps the profile when it is left out
				Config: enterpriseSSID(srv.URL, "  security  = 2\n  broadcast = false"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omada_wireless_network.corp", "radius_profile_id", "radius-1"),
					checkStoredWPA(t, srv.URL, map[string]any{"radiusProfileId": "radius-1", "versionEnt": float64(2)}),
				),
			},
			{ // leaving WPA-Enterprise clears its attributes
				Config: enterpriseSSID(srv.URL, `  psk = "example-key-123"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("omada_wireless_network.corp", "radius_profile_id"),
					resource.TestCheckNoResourceAttr("omada_wireless_network.corp", "enterprise_version"),
					checkStoredWPA(t, srv.URL, nil),
				),
			},
			{ // and switching back gets the defaults again
				Config: enterpriseSSID(srv.URL, ent),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omada_wireless_network.corp", "enterprise_version", "2"),
					checkStoredWPA(t, srv.URL, map[string]any{"radiusProfileId": "radius-1", "gikRekeyEnable": false}),
				),
			},
			{ // WPA-Enterprise to PPSK has to refill the PSK settings too
				Config: enterpriseSSID(srv.URL, "  security = 4\n  ppsk_profile_id = \"ppsk-1\""),
				Check:  resource.TestCheckResourceAttr("omada_wireless_network.corp", "psk_version", "2"),
			},
			{ // a key left in the config is not used
				Config: enterpriseSSID(srv.URL, ent+"\n  psk = \"example-key-123\""),
				Check:  checkStoredWPA(t, srv.URL, map[string]any{"radiusProfileId": "radius-1"}),
			},
			{
				Config:           enterpriseSSID(srv.URL, ent),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
		},
	})
}

func TestAccWirelessNetworkResourceEnterpriseValidation(t *testing.T) {
	srv := newMockController(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      enterpriseSSID(srv.URL, "  security = 2"),
				ExpectError: regexp.MustCompile(`radius_profile_id is required`),
			},
			{
				Config:      enterpriseSSID(srv.URL, "  security = 2\n  radius_profile_id = \"radius-1\"\n  psk_version = 4"),
				ExpectError: regexp.MustCompile(`psk_version does not apply`),
			},
			{
				Config:      enterpriseSSID(srv.URL, `  psk = "example-key-123"`+"\n"+`  radius_profile_id = "radius-1"`),
				ExpectError: regexp.MustCompile(`applies only to security = 2`),
			},
		},
	})
}
