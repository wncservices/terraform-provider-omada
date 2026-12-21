// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/wncservices/terraform-provider-omada/internal/omada"
)

// macType is a string type whose values compare by MAC address rather than by
// text, so `dc:a6:32:81:56:08` and `DC-A6-32-81-56-08` are the same value.
//
// This exists because the alternatives are all worse. The controller stores
// MACs upper-case and dash-separated, but Terraform will not let a provider
// rewrite a Required attribute — neither in state (an "inconsistent result
// after apply") nor during planning ("planned value does not match config
// value"). And simply keeping both spellings apart is dangerous rather than
// merely untidy: `mac` forces replacement, so an imported reservation whose
// config happened to use colons would plan a **destroy and recreate** over
// pure formatting. Semantic equality is the mechanism the framework provides
// for exactly this; it covers the values the provider writes during read and
// apply. Planning is the one place it does not reach, so a resource whose MAC can
// be imported also needs macKeepStateSpelling (below).
type macType struct {
	basetypes.StringType
}

var (
	_ basetypes.StringTypable                    = macType{}
	_ basetypes.StringValuableWithSemanticEquals = macValue{}
)

func (t macType) String() string { return "macType" }

func (t macType) Equal(o attr.Type) bool {
	other, ok := o.(macType)
	if !ok {
		return false
	}
	return t.StringType.Equal(other.StringType)
}

func (t macType) ValueType(context.Context) attr.Value { return macValue{} }

func (t macType) ValueFromString(_ context.Context, in basetypes.StringValue) (basetypes.StringValuable, diag.Diagnostics) {
	return macValue{StringValue: in}, nil
}

func (t macType) ValueFromTerraform(ctx context.Context, in tftypes.Value) (attr.Value, error) {
	attrValue, err := t.StringType.ValueFromTerraform(ctx, in)
	if err != nil {
		return nil, err
	}
	sv, ok := attrValue.(basetypes.StringValue)
	if !ok {
		return nil, fmt.Errorf("unexpected value type %T for macType", attrValue)
	}
	return macValue{StringValue: sv}, nil
}

// macValue is a single MAC address.
type macValue struct {
	basetypes.StringValue
}

func newMACValue(s string) macValue {
	return macValue{StringValue: basetypes.NewStringValue(s)}
}

func (v macValue) Type(context.Context) attr.Type { return macType{} }

func (v macValue) Equal(o attr.Value) bool {
	other, ok := o.(macValue)
	if !ok {
		return false
	}
	return v.StringValue.Equal(other.StringValue)
}

// StringSemanticEquals treats two spellings of the same MAC as equal, which is
// what stops a reformatted address from planning a replacement.
func (v macValue) StringSemanticEquals(_ context.Context, newValuable basetypes.StringValuable) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	other, ok := newValuable.(macValue)
	if !ok {
		diags.AddError("Unexpected value type", fmt.Sprintf("expected macValue, got %T", newValuable))
		return false, diags
	}
	if v.IsNull() || v.IsUnknown() || other.IsNull() || other.IsUnknown() {
		return v.StringValue.Equal(other.StringValue), diags
	}
	return omada.NormalizeMAC(v.ValueString()) == omada.NormalizeMAC(other.ValueString()), diags
}

// macKeepStateSpelling plans the MAC already in state when the config names the
// same address in another spelling.
//
// macType's semantic equality does not cover this on its own: the framework
// applies it only to values the provider writes during read or apply, never
// when it compares config with prior state to build a plan. So after an import,
// which stores the controller's `AA-BB-…` form, config written as `aa:bb:…`
// would plan an in-place update that does nothing but re-spell the address.
// Terraform accepts a planned value that differs from config when it equals the
// prior state, which is what this returns.
func macKeepStateSpelling() planmodifier.String { return macKeepStateSpellingModifier{} }

type macKeepStateSpellingModifier struct{}

func (m macKeepStateSpellingModifier) Description(context.Context) string {
	return "Keeps the MAC in state when the config spells the same address differently."
}

func (m macKeepStateSpellingModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m macKeepStateSpellingModifier) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.StateValue.IsNull() || req.StateValue.IsUnknown() ||
		req.PlanValue.IsNull() || req.PlanValue.IsUnknown() {
		return
	}
	if omada.NormalizeMAC(req.StateValue.ValueString()) == omada.NormalizeMAC(req.PlanValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}

// macRequiresReplace forces replacement when the MAC names another device,
// ignoring separator and case. It goes after macKeepStateSpelling, which has
// already put the state spelling back when the address is the same.
// stringplanmodifier.RequiresReplace compares raw strings, so on its own it
// would replace a device over a re-spelled address.
func macRequiresReplace() planmodifier.String {
	return stringplanmodifier.RequiresReplaceIf(macChanged,
		"Replaces the resource when the MAC names another device.",
		"Replaces the resource when the MAC names another device.")
}

// macChanged reports whether the MAC genuinely differs, ignoring separator and
// case. A MAC that is not known yet may differ, so it replaces too, as
// stringplanmodifier.RequiresReplace would: an update planned now could not
// become a replacement once the value is known.
func macChanged(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	if req.StateValue.IsNull() {
		return
	}
	if req.PlanValue.IsUnknown() {
		resp.RequiresReplace = true
		return
	}
	resp.RequiresReplace = omada.NormalizeMAC(req.StateValue.ValueString()) !=
		omada.NormalizeMAC(req.PlanValue.ValueString())
}

// planStateWhenNothingChanges makes a plan that changes nothing in config a
// no-op. Resources whose MAC can be imported call it from ModifyPlan.
//
// The framework marks every Computed attribute without UseStateForUnknown as
// unknown as soon as config and state differ as raw values, and it does so
// before any attribute plan modifier runs. After an import, the MAC differs
// only in spelling: macKeepStateSpelling puts the state value back, but by then
// every read-only and Optional+Computed attribute is already "(known after
// apply)", which still plans an update.
//
// So: fill each unknown in the plan whose config value is null (the framework
// marked it, the practitioner did not set it) from state. If the result equals
// state, nothing the practitioner configured differs, and the plan is the
// state. An unknown that comes from config (a value from another resource) is
// left alone, so such a plan never matches.
func planStateWhenNothingChanges(req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	filled, err := tftypes.Transform(req.Plan.Raw, func(p *tftypes.AttributePath, v tftypes.Value) (tftypes.Value, error) {
		if v.IsKnown() {
			return v, nil
		}
		if c, ok := valueAt(req.Config.Raw, p); !ok || !c.IsNull() {
			return v, nil
		}
		if s, ok := valueAt(req.State.Raw, p); ok {
			return s, nil
		}
		return v, nil
	})
	if err != nil || !filled.Equal(req.State.Raw) {
		return
	}
	resp.Plan.Raw = req.State.Raw.Copy()
}

// valueAt returns the value at p in v, and false when there is none.
func valueAt(v tftypes.Value, p *tftypes.AttributePath) (tftypes.Value, bool) {
	got, _, err := tftypes.WalkAttributePath(v, p)
	if err != nil {
		return tftypes.Value{}, false
	}
	val, ok := got.(tftypes.Value)
	return val, ok
}
