// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"regexp"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccFirewallACLResource_NonGatewayImport covers importing an ACL that is
// NOT type=gateway. On import only the id is known, so Read must search every
// ACL type rather than assuming gateway (regression test: an EAP ACL was
// previously unimportable).
func TestAccFirewallACLResource_NonGatewayImport(t *testing.T) {
	srv := newMockController(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testProviderConfig(srv.URL) + `
resource "omada_firewall_acl" "eap" {
  name            = "Deny ipv6"
  type            = "eap"
  policy          = "deny"
  source_ids      = ["net-a"]
  destination_ids = ["net-b"]
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omada_firewall_acl.eap", "type", "eap"),
					resource.TestCheckResourceAttr("omada_firewall_acl.eap", "policy", "deny"),
				),
			},
			{ // import by bare id — type must be discovered, not assumed
				ResourceName:      "omada_firewall_acl.eap",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccFirewallACLResource drives create → import → update of
// omada_firewall_acl against the in-test mock. Requires TF_ACC=1.
func TestAccFirewallACLResource(t *testing.T) {
	srv := newMockController(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{ // create — permit mgmt network to two others
				Config: testProviderConfig(srv.URL) + `
resource "omada_firewall_acl" "mgmt" {
  name            = "MGMT allow"
  policy          = "permit"
  protocols       = [256]
  source_ids      = ["net-mgmt"]
  destination_ids = ["net-a", "net-b"]
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("omada_firewall_acl.mgmt", "id"),
					resource.TestCheckResourceAttr("omada_firewall_acl.mgmt", "policy", "permit"),
					resource.TestCheckResourceAttr("omada_firewall_acl.mgmt", "type", "gateway"),
					resource.TestCheckResourceAttr("omada_firewall_acl.mgmt", "enable", "true"),
					resource.TestCheckResourceAttr("omada_firewall_acl.mgmt", "source_ids.0", "net-mgmt"),
					resource.TestCheckResourceAttr("omada_firewall_acl.mgmt", "destination_ids.#", "2"),
					resource.TestCheckResourceAttr("omada_firewall_acl.mgmt", "direction.lan_to_lan", "true"),
					resource.TestCheckResourceAttr("omada_firewall_acl.mgmt", "site_id", "site-1"),
				),
			},
			{ // import
				ResourceName:      "omada_firewall_acl.mgmt",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{ // update: deny + single destination
				Config: testProviderConfig(srv.URL) + `
resource "omada_firewall_acl" "mgmt" {
  name            = "MGMT deny"
  policy          = "deny"
  protocols       = [6, 17]
  source_ids      = ["net-mgmt"]
  destination_ids = ["net-a"]
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omada_firewall_acl.mgmt", "policy", "deny"),
					resource.TestCheckResourceAttr("omada_firewall_acl.mgmt", "protocols.#", "2"),
					resource.TestCheckResourceAttr("omada_firewall_acl.mgmt", "destination_ids.#", "1"),
				),
			},
		},
	})
}

// TestAccFirewallACLResource_ConnectionStates switches a rule from Auto to
// Manual states type and back. Each step fails with an inconsistent result if
// connection_states doesn't round-trip, and the import step proves Read
// derives it from the controller rather than from prior state.
func TestAccFirewallACLResource_ConnectionStates(t *testing.T) {
	srv := newMockController(t)
	config := func(extra string) string {
		return testProviderConfig(srv.URL) + `
resource "omada_firewall_acl" "iot" {
  name            = "IoT to Default"
  policy          = "deny"
  source_ids      = ["net-iot"]
  destination_ids = ["net-default"]
  ` + extra + `
}`
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config("")},
			{Config: config(`connection_states = ["new", "invalid"]`)},
			{ResourceName: "omada_firewall_acl.iot", ImportState: true, ImportStateVerify: true},
			{Config: config("")},
		},
	})
}

// connection_states is gateway-only: a switch or EAP rule is refused at plan
// time rather than failing after the controller drops it.
func TestAccFirewallACLResource_ConnectionStatesGatewayOnly(t *testing.T) {
	srv := newMockController(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: testProviderConfig(srv.URL) + `
resource "omada_firewall_acl" "sw" {
  type              = "switch"
  name              = "switch rule"
  policy            = "deny"
  source_ids        = ["net-iot"]
  destination_ids   = ["net-default"]
  connection_states = ["new"]
}`,
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`connection_states needs a gateway ACL`),
		}},
	})
}

// TestFirewallACLValidateConfig_ConnectionStates calls ValidateConfig directly:
// the acceptance harness cannot assert on warnings, and the permit+invalid
// warning is the one that guards against a silently widened firewall rule.
func TestFirewallACLValidateConfig_ConnectionStates(t *testing.T) {
	cases := []struct {
		name, aclType, policy string
		states                []string
		wantErr, wantWarn     bool
	}{
		{"deny new", "gateway", "deny", []string{"new"}, false, false},
		{"permit established", "gateway", "permit", []string{"established", "related"}, false, false},
		{"deny invalid", "gateway", "deny", []string{"invalid"}, false, false},
		{"permit invalid", "gateway", "permit", []string{"new", "invalid"}, false, true},
		{"permit invalid, default type", "", "permit", []string{"invalid"}, false, true},
		{"switch rule", "switch", "deny", []string{"new"}, true, false},
		{"no states", "eap", "permit", nil, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var resp fwresource.ValidateConfigResponse
			r := &firewallACLResource{}
			r.ValidateConfig(context.Background(), fwresource.ValidateConfigRequest{
				Config: aclTestConfig(t, r, tc.aclType, tc.policy, tc.states),
			}, &resp)
			if got := resp.Diagnostics.ErrorsCount() > 0; got != tc.wantErr {
				t.Errorf("error = %v, want %v: %v", got, tc.wantErr, resp.Diagnostics)
			}
			if got := resp.Diagnostics.WarningsCount() > 0; got != tc.wantWarn {
				t.Errorf("warning = %v, want %v: %v", got, tc.wantWarn, resp.Diagnostics)
			}
		})
	}
}

// aclTestConfig builds a config with every attribute null except type, policy
// and connection_states ("" and nil leave those null too).
func aclTestConfig(t *testing.T, r *firewallACLResource, aclType, policy string, states []string) tfsdk.Config {
	t.Helper()
	ctx := context.Background()
	var sr fwresource.SchemaResponse
	r.Schema(ctx, fwresource.SchemaRequest{}, &sr)
	objType, ok := sr.Schema.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatal("schema is not an object")
	}
	vals := map[string]tftypes.Value{}
	for name, at := range objType.AttributeTypes {
		vals[name] = tftypes.NewValue(at, nil)
	}
	if aclType != "" {
		vals["type"] = tftypes.NewValue(tftypes.String, aclType)
	}
	vals["policy"] = tftypes.NewValue(tftypes.String, policy)
	if states != nil {
		elems := make([]tftypes.Value, 0, len(states))
		for _, s := range states {
			elems = append(elems, tftypes.NewValue(tftypes.String, s))
		}
		vals["connection_states"] = tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, elems)
	}
	return tfsdk.Config{Schema: sr.Schema, Raw: tftypes.NewValue(objType, vals)}
}
