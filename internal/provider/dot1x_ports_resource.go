// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/wncservices/terraform-provider-omada/internal/omada"
)

var (
	_ resource.Resource                = &dot1xPortsResource{}
	_ resource.ResourceWithConfigure   = &dot1xPortsResource{}
	_ resource.ResourceWithImportState = &dot1xPortsResource{}
)

func NewDot1XPortsResource() resource.Resource { return &dot1xPortsResource{} }

type dot1xPortsResource struct{ data *providerData }

type dot1xSwitchModel struct {
	Dot1X  []int64 `tfsdk:"dot1x_ports"`
	MAB    []int64 `tfsdk:"mab_ports"`
	Hybrid []int64 `tfsdk:"hybrid_ports"`
}

type dot1xPortsModel struct {
	ID       types.String                `tfsdk:"id"`
	Site     types.String                `tfsdk:"site"`
	Switches map[string]dot1xSwitchModel `tfsdk:"switches"`
}

func (r *dot1xPortsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dot1x_ports"
}

func (r *dot1xPortsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	ports := func(desc string) schema.SetAttribute {
		return schema.SetAttribute{
			ElementType: types.Int64Type, Optional: true, Computed: true, MarkdownDescription: desc,
			Default:    setdefault.StaticValue(types.SetValueMust(types.Int64Type, nil)),
			Validators: []validator.Set{setvalidator.ValueInt64sAre(int64validator.AtLeast(1))},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages which switch ports enforce 802.1X (Settings → Authentication → 802.1X). " +
			"Whether 802.1X is on at all, and its RADIUS profile, are `omada_dot1x`.\n\n" +
			"The controller stores one selection per site and replaces it as a whole, so there is one " +
			"instance per site and `switches` **must list every switch**, with empty sets for a switch " +
			"that enforces nothing. A port in no set is not enforced. Destroying the resource leaves " +
			"the selection as it is.\n\n" +
			"~> **The controller ignores a changed selection while 802.1X is off** and still reports " +
			"success; the provider turns that into an error. Enable first (`depends_on` the `omada_dot1x` " +
			"resource), and clear ports in one apply before disabling in the next.\n\n" +
			"~> **Enforcing on the wrong port cuts off what is behind it**, including the controller. " +
			"Stacked switches are not supported.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"site": schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Site name. Defaults to the primary site. Changing forces replacement.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()}},
			"switches": schema.MapNestedAttribute{
				Required:            true,
				MarkdownDescription: "Enforced ports, keyed by switch MAC address written as `AA-BB-CC-DD-EE-FF`.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"dot1x_ports":  ports("Ports requiring 802.1X."),
					"mab_ports":    ports("Ports using MAC authentication only. Not every switch supports it."),
					"hybrid_ports": ports("Ports trying 802.1X and then MAC authentication."),
				}},
			},
		},
	}
}

func (r *dot1xPortsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	data, ok := req.ProviderData.(*providerData)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("got %T", req.ProviderData))
		return
	}
	r.data = data
}

func (r *dot1xPortsResource) resolve(ctx context.Context, m *dot1xPortsModel, diags *diag.Diagnostics) string {
	name := r.data.defaultSite
	if !m.Site.IsNull() && !m.Site.IsUnknown() && m.Site.ValueString() != "" {
		name = m.Site.ValueString()
	}
	site, err := r.data.client.ResolveSite(ctx, name)
	if err != nil {
		diags.AddError("Unable to resolve site", err.Error())
		return ""
	}
	m.ID, m.Site = types.StringValue(site.ID), types.StringValue(site.Name)
	return site.ID
}

func int64sToInts(in []int64) []int {
	out := make([]int, len(in))
	for i, v := range in {
		out[i] = int(v)
	}
	slices.Sort(out)
	return out
}

func intsToInt64s(in []int) []int64 {
	out := make([]int64, len(in))
	for i, v := range in {
		out[i] = int64(v)
	}
	return out
}

func (r *dot1xPortsResource) write(ctx context.Context, m *dot1xPortsModel, diags *diag.Diagnostics) {
	sel := make(map[string]omada.Dot1XSwitchPorts, len(m.Switches))
	for mac, s := range m.Switches {
		if mac != omada.NormalizeMAC(mac) {
			diags.AddAttributeError(path.Root("switches"), "Switch MAC spelling",
				fmt.Sprintf("write %q as %q", mac, omada.NormalizeMAC(mac)))
			return
		}
		seen := map[int64]bool{}
		for _, p := range slices.Concat(s.Dot1X, s.MAB, s.Hybrid) {
			if seen[p] {
				diags.AddAttributeError(path.Root("switches"), "Port in two sets",
					fmt.Sprintf("port %d of switch %s is listed under more than one method", p, mac))
				return
			}
			seen[p] = true
		}
		sel[mac] = omada.Dot1XSwitchPorts{Dot1X: int64sToInts(s.Dot1X), MABOnly: int64sToInts(s.MAB), Hybrid: int64sToInts(s.Hybrid)}
	}
	siteID := r.resolve(ctx, m, diags)
	if siteID == "" {
		return
	}
	if err := r.data.client.SetDot1XPorts(ctx, siteID, sel); err != nil {
		diags.AddError("Unable to set 802.1X ports", err.Error())
		return
	}
	got, err := r.data.client.ListDot1XPorts(ctx, siteID)
	if err != nil {
		diags.AddError("Unable to read 802.1X ports after writing", err.Error())
		return
	}
	// A switch can accept the write and ignore a method it does not support.
	for mac, want := range sel {
		have := got[mac]
		slices.Sort(have.Dot1X)
		slices.Sort(have.MABOnly)
		slices.Sort(have.Hybrid)
		if !slices.Equal(want.Dot1X, have.Dot1X) || !slices.Equal(want.MABOnly, have.MABOnly) || !slices.Equal(want.Hybrid, have.Hybrid) {
			diags.AddError("802.1X ports not applied",
				fmt.Sprintf("switch %s holds 802.1X %v, MAC only %v, both %v after the write", mac, have.Dot1X, have.MABOnly, have.Hybrid))
			return
		}
	}
}

func (r *dot1xPortsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan dot1xPortsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.write(ctx, &plan, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *dot1xPortsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan dot1xPortsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.write(ctx, &plan, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *dot1xPortsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state dot1xPortsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	siteID := r.resolve(ctx, &state, &resp.Diagnostics)
	if siteID == "" {
		return
	}
	// An error is reported, not read as "gone": dropping the resource would plan
	// a write of the whole selection.
	got, err := r.data.client.ListDot1XPorts(ctx, siteID)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read 802.1X ports", err.Error())
		return
	}
	state.Switches = make(map[string]dot1xSwitchModel, len(got))
	for mac, s := range got {
		state.Switches[mac] = dot1xSwitchModel{Dot1X: intsToInt64s(s.Dot1X), MAB: intsToInt64s(s.MABOnly), Hybrid: intsToInt64s(s.Hybrid)}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *dot1xPortsResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("802.1X ports left as they are",
		"Terraform has only stopped managing the selection. Ports that enforced 802.1X still do.")
}

// ImportState takes the site name.
func (r *dot1xPortsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("site"), req.ID)...)
}
