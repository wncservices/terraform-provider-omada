// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/wncservices/terraform-provider-omada/internal/omada"
)

var (
	_ resource.Resource                = &ppskProfileResource{}
	_ resource.ResourceWithConfigure   = &ppskProfileResource{}
	_ resource.ResourceWithImportState = &ppskProfileResource{}
	_ resource.ResourceWithModifyPlan  = &ppskProfileResource{}
)

func NewPPSKProfileResource() resource.Resource { return &ppskProfileResource{} }

type ppskProfileResource struct{ data *providerData }

type ppskEntryModel struct {
	Name        types.String `tfsdk:"name"`
	Key         types.String `tfsdk:"key"`
	KeyRevision types.Int64  `tfsdk:"key_revision"`
	VLANID      types.Int64  `tfsdk:"vlan_id"`
	MAC         types.String `tfsdk:"mac"`
}

type ppskProfileResourceModel struct {
	ID      types.String     `tfsdk:"id"`
	Site    types.String     `tfsdk:"site"`
	SiteID  types.String     `tfsdk:"site_id"`
	Name    types.String     `tfsdk:"name"`
	Entries []ppskEntryModel `tfsdk:"entry"`
}

func (r *ppskProfileResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ppsk_profile"
}

func (r *ppskProfileResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a PPSK (Private PSK) profile: the per-user passphrases of a " +
			"\"PPSK without RADIUS\" SSID. Each entry is one passphrase, optionally bound to its own VLAN " +
			"and client MAC; attach the profile with `omada_wireless_network.ppsk_profile_id` and `security = 4`.\n\n" +
			"~> **Requires Open API credentials** (`openapi_client_id` / `openapi_client_secret`): PPSK " +
			"profiles are managed through the controller's Open API, so plan and refresh need them too.\n\n" +
			"~> **`key` is write-only.** The controller returns every PPSK key in **plaintext**, which is why " +
			"this provider never reads them back into state. The controller replaces the whole profile on every " +
			"update, so an entry whose `key` is not re-supplied is sent with the key it already has (matched by " +
			"entry `name`). Renaming an entry is a new entry and needs its `key`.\n\n" +
			"PPSK without RADIUS does not support WPA3-SAE, so an SSID using it cannot include 6 GHz.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"site": schema.StringAttribute{
				// Optional+Computed with the canonical name, per DESIGN.md §2.7a.
				Optional: true, Computed: true,
				MarkdownDescription: "Site name. Defaults to the primary site. Changing forces replacement.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace(),
				},
			},
			"site_id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{
				Required:            true,
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 64)},
				MarkdownDescription: "Profile name (1-64 characters).",
			},
		},
		Blocks: map[string]schema.Block{
			"entry": schema.ListNestedBlock{
				MarkdownDescription: "One passphrase. Entries are identified by `name`, which must be unique in the profile.",
				Validators:          []validator.List{listvalidator.SizeAtLeast(1)},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{
							Required:            true,
							Validators:          []validator.String{stringvalidator.LengthBetween(1, 64)},
							MarkdownDescription: "Entry name (1-64 characters), e.g. the person or device it belongs to.",
						},
						"key": schema.StringAttribute{
							Optional:  true,
							Sensitive: true,
							// Write-only, like omada_wireless_network.psk: Sensitive
							// alone would still store the configured value in state.
							WriteOnly:  true,
							Validators: []validator.String{stringvalidator.LengthBetween(8, 63)},
							MarkdownDescription: "Passphrase (8-63 printable ASCII characters). **Write-only**: supplied on apply, " +
								"never read back and never persisted to state or plan. Required for a new entry; omit it later " +
								"to keep the key the controller already has. Supply it through an ephemeral value.",
						},
						"key_revision": schema.Int64Attribute{
							Optional:   true,
							Validators: []validator.Int64{int64validator.AtLeast(1)},
							MarkdownDescription: "Non-secret key revision, starting at 1. Increment it whenever `key` changes: write-only " +
								"`key` cannot cause a plan difference itself. With a revision set, `key` is sent only for a new entry " +
								"or when the revision changes, and a changed revision requires `key`. Stored in state only, never " +
								"sent to Omada. When omitted, `key` is sent on every apply that supplies it.",
						},
						"vlan_id": schema.Int64Attribute{
							Optional:            true,
							Validators:          []validator.Int64{int64validator.Between(1, 4094)},
							MarkdownDescription: "VLAN for clients using this key. Omit for none: they land on the SSID's own (untagged) network.",
						},
						"mac": schema.StringAttribute{
							Optional: true,
							Validators: []validator.String{stringvalidator.RegexMatches(
								regexp.MustCompile(`^([0-9A-F]{2}-){5}[0-9A-F]{2}$`),
								"must be an uppercase, dash-separated MAC such as AA-BB-CC-00-11-22")},
							MarkdownDescription: "Only this client may use the key, as `AA-BB-CC-00-11-22`. Omit to allow any client.",
						},
					},
				},
			},
		},
	}
}

func (r *ppskProfileResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *ppskProfileResource) resolveSite(ctx context.Context, m ppskProfileResourceModel, diags *diag.Diagnostics) (string, string) {
	name := r.data.defaultSite
	if !m.Site.IsNull() && !m.Site.IsUnknown() && m.Site.ValueString() != "" {
		name = m.Site.ValueString()
	}
	site, err := r.data.client.ResolveSite(ctx, name)
	if err != nil {
		diags.AddError("Unable to resolve site", err.Error())
		return "", ""
	}
	return site.ID, site.Name
}

// entries renders the plan for the client. Keys come from cfg (write-only
// values are null in the plan); a key is left empty — so the client keeps the
// controller's — when the entry has a revision equal to the one in state.
func (m ppskProfileResourceModel) entries(cfg, state *ppskProfileResourceModel) []omada.PPSKEntryInput {
	prior := map[string]types.Int64{}
	if state != nil {
		for _, e := range state.Entries {
			prior[e.Name.ValueString()] = e.KeyRevision
		}
	}
	out := make([]omada.PPSKEntryInput, 0, len(m.Entries))
	for i, e := range m.Entries {
		in := omada.PPSKEntryInput{PPSKEntry: omada.PPSKEntry{
			Name: e.Name.ValueString(),
			VLAN: int(e.VLANID.ValueInt64()),
			MAC:  e.MAC.ValueString(),
		}}
		if cfg != nil && i < len(cfg.Entries) {
			in.Key = cfg.Entries[i].Key.ValueString()
		}
		if old, ok := prior[in.Name]; ok && !e.KeyRevision.IsNull() && e.KeyRevision.Equal(old) {
			in.Key = ""
		}
		out = append(out, in)
	}
	return out
}

// refresh fills the model from the controller, keeping the configured entry
// order (matched by name) and carrying key_revision forward. Keys stay null.
func (m *ppskProfileResourceModel) refresh(p *omada.PPSKProfile) {
	m.ID = types.StringValue(p.ID)
	m.Name = types.StringValue(p.Name)

	got := map[string]omada.PPSKEntry{}
	for _, e := range p.Entries {
		got[e.Name] = e
	}
	revs := map[string]types.Int64{}
	order := make([]string, 0, len(p.Entries))
	for _, e := range m.Entries {
		n := e.Name.ValueString()
		revs[n] = e.KeyRevision
		if _, ok := got[n]; ok {
			order = append(order, n)
			delete(got, n)
		}
	}
	for _, e := range p.Entries {
		if _, ok := got[e.Name]; ok {
			order = append(order, e.Name)
		}
	}
	byName := map[string]omada.PPSKEntry{}
	for _, e := range p.Entries {
		byName[e.Name] = e
	}

	entries := make([]ppskEntryModel, 0, len(order))
	for _, n := range order {
		e := byName[n]
		em := ppskEntryModel{
			Name:        types.StringValue(e.Name),
			Key:         types.StringNull(),
			KeyRevision: types.Int64Null(),
			VLANID:      types.Int64Null(),
			MAC:         types.StringNull(),
		}
		if rev, ok := revs[n]; ok {
			em.KeyRevision = rev
		}
		if e.VLAN != 0 {
			em.VLANID = types.Int64Value(int64(e.VLAN))
		}
		if e.MAC != "" {
			em.MAC = types.StringValue(e.MAC)
		}
		entries = append(entries, em)
	}
	m.Entries = entries
}

func (r *ppskProfileResource) read(ctx context.Context, siteID, id string, m *ppskProfileResourceModel, diags *diag.Diagnostics) {
	p, err := r.data.client.GetPPSKProfile(ctx, siteID, id)
	if err != nil {
		diags.AddError("Unable to read ppsk profile", err.Error())
		return
	}
	m.refresh(p)
}

func (r *ppskProfileResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, cfg ppskProfileResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	siteID, siteName := r.resolveSite(ctx, plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := r.data.client.CreatePPSKProfile(ctx, siteID, plan.Name.ValueString(), plan.entries(&cfg, nil))
	if err != nil {
		resp.Diagnostics.AddError("Unable to create ppsk profile", err.Error())
		return
	}
	r.read(ctx, siteID, id, &plan, &resp.Diagnostics)
	plan.SiteID = types.StringValue(siteID)
	plan.Site = types.StringValue(siteName)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ppskProfileResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ppskProfileResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	siteID, siteName := r.resolveSite(ctx, state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	p, err := r.data.client.GetPPSKProfile(ctx, siteID, state.ID.ValueString())
	if errors.Is(err, omada.ErrPPSKProfileNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to read ppsk profile", err.Error())
		return
	}
	state.refresh(p)
	state.SiteID = types.StringValue(siteID)
	state.Site = types.StringValue(siteName)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ppskProfileResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state, cfg ppskProfileResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	siteID := state.SiteID.ValueString()
	id := state.ID.ValueString()
	if err := r.data.client.UpdatePPSKProfile(ctx, siteID, id, plan.Name.ValueString(), plan.entries(&cfg, &state)); err != nil {
		resp.Diagnostics.AddError("Unable to update ppsk profile", err.Error())
		return
	}
	r.read(ctx, siteID, id, &plan, &resp.Diagnostics)
	plan.SiteID = state.SiteID
	plan.Site = state.Site
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ppskProfileResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ppskProfileResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.data.client.DeletePPSKProfile(ctx, state.SiteID.ValueString(), state.ID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Unable to delete ppsk profile", err.Error())
	}
}

// ModifyPlan rejects, at plan time, entries that would be sent without a key:
// duplicate names, and an entry that is new or whose key_revision changed but
// has no key. Apply rechecks in the client, since ephemeral keys may be unknown here.
func (r *ppskProfileResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan, cfg ppskProfileResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	prior := map[string]types.Int64{}
	if !req.State.Raw.IsNull() {
		var state ppskProfileResourceModel
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		for _, e := range state.Entries {
			prior[e.Name.ValueString()] = e.KeyRevision
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	seen := map[string]bool{}
	for i, e := range plan.Entries {
		if e.Name.IsUnknown() || i >= len(cfg.Entries) {
			continue
		}
		n := e.Name.ValueString()
		at := path.Root("entry").AtListIndex(i)
		if seen[n] {
			resp.Diagnostics.AddAttributeError(at.AtName("name"), "Duplicate entry name",
				fmt.Sprintf("entry name %q is used twice: names identify entries.", n))
			continue
		}
		seen[n] = true
		key := cfg.Entries[i].Key
		if key.IsUnknown() || key.ValueString() != "" {
			continue
		}
		old, existed := prior[n]
		switch {
		case !existed:
			resp.Diagnostics.AddAttributeError(at.AtName("key"), "Missing key for new entry",
				fmt.Sprintf("entry %q is not on the controller yet, so it needs a key.", n))
		case !e.KeyRevision.IsNull() && !e.KeyRevision.IsUnknown() && !e.KeyRevision.Equal(old):
			resp.Diagnostics.AddAttributeError(at.AtName("key"), "Missing key for revision",
				fmt.Sprintf("entry %q: key must be supplied when key_revision changes or is first configured.", n))
		}
	}
}

// ImportState takes the profile id, or "<site>/<id>". Keys cannot be imported:
// the provider never reads them back.
func (r *ppskProfileResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := req.ID
	if site, rest, found := strings.Cut(id, "/"); found {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("site"), site)...)
		id = rest
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
