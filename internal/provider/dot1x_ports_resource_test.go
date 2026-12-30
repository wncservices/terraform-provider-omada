// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

const dot1xOn = `
resource "omada_dot1x" "this" {
  enable            = true
  radius_profile_id = "radius-1"
  nas_id            = "example-nas"
}`

const dot1xSwitches = dot1xOn + `
resource "omada_dot1x_ports" "this" {
  depends_on = [omada_dot1x.this]
  switches = {
    "00-00-5E-00-53-01" = { dot1x_ports = [2], mab_ports = [4], hybrid_ports = [3] }
    "00-00-5E-00-53-02" = {}
  }
}`

// The mock drops the selection on any dot1x write that omits it, as the
// controller does, so the second step fails unless omada_dot1x carries it over.
func TestAccDot1XPortsResource(t *testing.T) {
	srv := newMockController(t)
	empty := resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:           testProviderConfig(srv.URL) + dot1xSwitches,
				ConfigPlanChecks: empty,
				Check:            resource.TestCheckResourceAttr("omada_dot1x_ports.this", "switches.00-00-5E-00-53-01.dot1x_ports.#", "1"),
			},
			{
				// An omada_dot1x update on its own must keep the selection.
				Config:           testProviderConfig(srv.URL) + strings.Replace(dot1xSwitches, "example-nas", "other-nas", 1),
				ConfigPlanChecks: empty,
			},
			{
				ResourceName:      "omada_dot1x_ports.this",
				ImportState:       true,
				ImportStateId:     "Default",
				ImportStateVerify: true,
			},
			{
				Config: testProviderConfig(srv.URL) + strings.Replace(dot1xOn, "= true", "= false", 1) + `
resource "omada_dot1x_ports" "this" {
  depends_on = [omada_dot1x.this]
  switches = {
    "00-00-5E-00-53-01" = {}
    "00-00-5E-00-53-02" = {}
  }
}`,
				ExpectError: regexp.MustCompile(`not applied`),
			},
			{
				Config: testProviderConfig(srv.URL) + `
resource "omada_dot1x_ports" "this" {
  switches = { "00-00-5E-00-53-01" = { dot1x_ports = [2] } }
}`,
				ExpectError: regexp.MustCompile(`is not listed`),
			},
			{
				Config: testProviderConfig(srv.URL) + `
resource "omada_dot1x_ports" "this" {
  switches = { "00-00-5E-00-53-01" = { dot1x_ports = [2], mab_ports = [2] } }
}`,
				ExpectError: regexp.MustCompile(`more than one method`),
			},
		},
	})
}
