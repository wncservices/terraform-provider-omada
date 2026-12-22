// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// macImportSpellingSteps adopts a device whose MAC the config spells with
// colons, forgets it, imports it again for real, and then expects a plan with
// colon config to be empty. Last, it checks that a different MAC still
// plans a replacement, so the fix cannot hide a real change.
//
// The import stores the controller's dash spelling, so state and config spell
// the same MAC differently. The MAC forces replacement, and the framework
// applies macType's semantic equality only to values a provider writes during
// read or apply, never to config compared with state while planning, so
// without macKeepStateSpelling this plans a destroy and recreate.
//
// providerConfig is the provider block, resourceConfig the resource block,
// addr the resource address (type.name), macAttr the MAC attribute, importID
// the import id and wantMAC the dash spelling the import must store.
func macImportSpellingSteps(providerConfig, resourceConfig, addr, macAttr, importID, wantMAC string) []resource.TestStep {
	config := providerConfig + resourceConfig
	colonMAC := strings.ToLower(strings.ReplaceAll(wantMAC, "-", ":"))
	otherConfig := providerConfig + strings.Replace(resourceConfig, colonMAC, "02:00:5e:00:00:01", 1)
	return []resource.TestStep{
		{Config: config},
		{
			// Forget the resource without destroying it, so the next step
			// imports it the way a practitioner adopting a device would.
			Config: providerConfig + fmt.Sprintf(`
removed {
  from = %s
  lifecycle {
    destroy = false
  }
}`, addr),
		},
		{
			Config:             config,
			ResourceName:       addr,
			ImportState:        true,
			ImportStateId:      importID,
			ImportStatePersist: true,
			ImportStateCheck: func(states []*terraform.InstanceState) error {
				if got := states[0].Attributes[macAttr]; got != wantMAC {
					return fmt.Errorf("imported %s = %q, want the controller's spelling %q", macAttr, got, wantMAC)
				}
				if strings.Contains(resourceConfig, wantMAC) {
					return fmt.Errorf("the config must spell the MAC differently from %q for this test to mean anything", wantMAC)
				}
				return nil
			},
		},
		{
			// Colon config against dash state: no replacement, and no in-place
			// re-spelling or "(known after apply)" either.
			Config:   config,
			PlanOnly: true,
		},
		{
			Config:             otherConfig,
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PostApplyPostRefresh: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate),
				},
			},
		},
	}
}
