// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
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
