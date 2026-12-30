// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/wncservices/terraform-provider-omada/internal/omada"
)

var (
	_ resource.Resource                = &networkResource{}
	_ resource.ResourceWithConfigure   = &networkResource{}
	_ resource.ResourceWithImportState = &networkResource{}
)

func NewNetworkResource() resource.Resource { return &networkResource{} }

type networkResource struct{ data *providerData }

type networkResourceModel struct {
	ID            types.String `tfsdk:"id"`
	Site          types.String `tfsdk:"site"`
	SiteID        types.String `tfsdk:"site_id"`
	Name          types.String `tfsdk:"name"`
	Purpose       types.String `tfsdk:"purpose"`
	VLANID        types.Int64  `tfsdk:"vlan_id"`
	VLANType      types.Int64  `tfsdk:"vlan_type"`
	Application   types.Int64  `tfsdk:"application"`
	GatewaySubnet types.String `tfsdk:"gateway_subnet"`
	InterfaceIDs  types.List   `tfsdk:"interface_ids"`

	Isolation         types.Bool   `tfsdk:"isolation"`
	AllLan            types.Bool   `tfsdk:"all_lan"`
	Portal            types.Bool   `tfsdk:"portal_enable"`
	RateLimit         types.Bool   `tfsdk:"rate_limit_enable"`
	QosQueue          types.Bool   `tfsdk:"qos_queue_enable"`
	AccessControlRule types.Bool   `tfsdk:"access_control_rule"`
	ArpDetection      types.Bool   `tfsdk:"arp_detection_enable"`
	IGMPSnoop         types.Bool   `tfsdk:"igmp_snoop_enable"`
	FastLeave         types.Bool   `tfsdk:"fast_leave_enable"`
	MLDSnoop          types.Bool   `tfsdk:"mld_snoop_enable"`
	DHCPL2Relay       types.Bool   `tfsdk:"dhcp_l2_relay_enable"`
	DHCPGuard         types.Bool   `tfsdk:"dhcp_guard_enable"`
	DHCPv6Guard       types.Bool   `tfsdk:"dhcpv6_guard_enable"`
	IPv6              types.Object `tfsdk:"ipv6"`

	DHCPEnabled   types.Bool   `tfsdk:"dhcp_enabled"`
	DHCPStart     types.String `tfsdk:"dhcp_start"`
	DHCPEnd       types.String `tfsdk:"dhcp_end"`
	DHCPLeaseTime types.Int64  `tfsdk:"dhcp_lease_time"`
	DHCPDNSMode   types.String `tfsdk:"dhcp_dns_mode"`
	DHCPOptions   types.List   `tfsdk:"dhcp_options"`

	DHCPGateway      types.String `tfsdk:"dhcp_gateway"`
	DHCPPrimaryDNS   types.String `tfsdk:"dhcp_primary_dns"`
	DHCPSecondaryDNS types.String `tfsdk:"dhcp_secondary_dns"`
}

var dhcpOptionAttrTypes = map[string]attr.Type{
	"code":  types.Int64Type,
	"type":  types.Int64Type,
	"value": types.StringType,
}

type dhcpOptionModel struct {
	Code  types.Int64  `tfsdk:"code"`
	Type  types.Int64  `tfsdk:"type"`
	Value types.String `tfsdk:"value"`
}

// IPv6: modelled as nested objects rather than a bare enable int, matching
// the shape confirmed live for "Get from Prefix Delegation" (proto "rdnss").
// Other IPv6 Interface Type modes the controller UI offers are unverified —
// see NetworkIPv6Config in internal/omada/networks.go.
type ipv6RDNSSModel struct {
	PreType  types.Int64  `tfsdk:"pre_type"`
	PortUUID types.String `tfsdk:"port_uuid"`
	PreID    types.Int64  `tfsdk:"pre_id"`
	DNSv6    types.String `tfsdk:"dns_v6"`
}

var ipv6RDNSSAttrTypes = map[string]attr.Type{
	"pre_type":  types.Int64Type,
	"port_uuid": types.StringType,
	"pre_id":    types.Int64Type,
	"dns_v6":    types.StringType,
}

type ipv6RAModel struct {
	Enable            types.Bool  `tfsdk:"enable"`
	Preference        types.Int64 `tfsdk:"preference"`
	ValidLifetime     types.Int64 `tfsdk:"valid_lifetime"`
	PreferredLifetime types.Int64 `tfsdk:"preferred_lifetime"`
}

var ipv6RAAttrTypes = map[string]attr.Type{
	"enable":             types.BoolType,
	"preference":         types.Int64Type,
	"valid_lifetime":     types.Int64Type,
	"preferred_lifetime": types.Int64Type,
}

type ipv6Model struct {
	Enable types.Bool   `tfsdk:"enable"`
	Proto  types.String `tfsdk:"proto"`
	RDNSS  types.Object `tfsdk:"rdnss"`
	RA     types.Object `tfsdk:"ra"`
}

var ipv6AttrTypes = map[string]attr.Type{
	"enable": types.BoolType,
	"proto":  types.StringType,
	"rdnss":  types.ObjectType{AttrTypes: ipv6RDNSSAttrTypes},
	"ra":     types.ObjectType{AttrTypes: ipv6RAAttrTypes},
}

// ipv6ObjectValue builds the ipv6 nested object from the controller's
// lanNetworkIpv6Config. rdnss/ra are null (not just zero-valued) when the
// controller omitted them entirely, matching how a disabled network reports
// only {"enable": 0} with no other keys.
func ipv6ObjectValue(c omada.NetworkIPv6Config) (types.Object, diag.Diagnostics) {
	var diags diag.Diagnostics

	rdnss := types.ObjectNull(ipv6RDNSSAttrTypes)
	if c.RDNSS != nil {
		v, d := types.ObjectValue(ipv6RDNSSAttrTypes, map[string]attr.Value{
			"pre_type":  types.Int64Value(int64(c.RDNSS.PreType)),
			"port_uuid": types.StringValue(c.RDNSS.PortUUID),
			"pre_id":    types.Int64Value(int64(c.RDNSS.PreID)),
			"dns_v6":    types.StringValue(c.RDNSS.DNSv6),
		})
		diags.Append(d...)
		rdnss = v
	}

	ra := types.ObjectNull(ipv6RAAttrTypes)
	if c.RA != nil {
		v, d := types.ObjectValue(ipv6RAAttrTypes, map[string]attr.Value{
			"enable":             types.BoolValue(c.RA.Enable),
			"preference":         types.Int64Value(int64(c.RA.Preference)),
			"valid_lifetime":     types.Int64Value(int64(c.RA.ValidLifetime)),
			"preferred_lifetime": types.Int64Value(int64(c.RA.PreferredLifetime)),
		})
		diags.Append(d...)
		ra = v
	}

	proto := types.StringNull()
	if c.Proto != "" {
		proto = types.StringValue(c.Proto)
	}

	obj, d := types.ObjectValue(ipv6AttrTypes, map[string]attr.Value{
		"enable": types.BoolValue(c.Enable != 0),
		"proto":  proto,
		"rdnss":  rdnss,
		"ra":     ra,
	})
	diags.Append(d...)
	return obj, diags
}

func (r *networkResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_network"
}

func (r *networkResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	b := func(desc string) schema.BoolAttribute {
		return schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: desc}
	}
	i := func(desc string) schema.Int64Attribute {
		return schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: desc}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a LAN network (VLAN) on the Omada controller, including its DHCP server, DHCP options and per-VLAN switching/security toggles.\n\n" +
			"Unset attributes keep their current controller value, and derived fields (address-pool ranges, counters) are preserved on update.\n\n" +
			"~> **Creating an `interface` network needs Open API credentials** (`openapi_client_id` / " +
			"`openapi_client_secret`), `gateway_subnet` and `interface_ids`. A `vlan` network, and import, " +
			"read, update and delete of either kind, do not.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Controller-assigned network ID.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"site": schema.StringAttribute{
				MarkdownDescription: "Site name. Defaults to the controller's primary site. Changing this forces replacement.",
				Optional:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"site_id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name":    schema.StringAttribute{Required: true, MarkdownDescription: "Network name."},
			"vlan_id": schema.Int64Attribute{Required: true, MarkdownDescription: "VLAN ID (1-4094)."},
			"purpose": schema.StringAttribute{
				MarkdownDescription: "`interface` for a routed VLAN with a gateway + DHCP, or `vlan` for an L2-only VLAN.",
				Optional:            true, Computed: true,
				Default: stringdefault.StaticString("interface"),
			},
			"vlan_type":   i("VLAN type code."),
			"application": i("Application code."),
			"gateway_subnet": schema.StringAttribute{
				MarkdownDescription: "Gateway IP + subnet in CIDR, e.g. `10.10.30.1/24`. Only for `interface` networks.",
				Optional:            true, Computed: true,
			},
			"interface_ids": schema.ListAttribute{
				MarkdownDescription: "Gateway LAN interface IDs this network attaches to. Required to create an `interface` network; read them from an existing network, e.g. from its state after `terraform import`.",
				ElementType:         types.StringType,
				Optional:            true, Computed: true,
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			},

			"isolation":            b("Isolate this network from other LANs (guest isolation)."),
			"all_lan":              b("Applies to all LANs."),
			"portal_enable":        b("Captive portal on this network."),
			"rate_limit_enable":    b("Rate limiting on this network."),
			"qos_queue_enable":     b("QoS queueing."),
			"access_control_rule":  b("Whether ACL rules apply to this network."),
			"arp_detection_enable": b("ARP inspection/detection."),
			"igmp_snoop_enable":    b("IGMP snooping."),
			"fast_leave_enable":    b("IGMP fast-leave."),
			"mld_snoop_enable":     b("MLD snooping (IPv6)."),
			"dhcp_l2_relay_enable": b("DHCP L2 relay."),
			"dhcp_guard_enable":    b("Rogue-DHCP protection (distinct from the DHCP server)."),
			"dhcpv6_guard_enable":  b("Rogue-DHCPv6 protection."),
			"ipv6": schema.SingleNestedAttribute{
				MarkdownDescription: "IPv6 configuration for the network. Omitting `proto`/`rdnss`/`ra` and setting " +
					"`enable = false` matches a disabled network exactly (the controller reports no other keys at " +
					"all in that state). Only the \"Get from Prefix Delegation\" mode (`proto = \"rdnss\"`) is " +
					"verified against a live controller; the other IPv6 Interface Type modes the UI offers " +
					"(DHCPv6, SLAAC+Stateless DHCP, Pass-Through) use payload shapes this attribute does not model.",
				Optional: true, Computed: true,
				Attributes: map[string]schema.Attribute{
					"enable": schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Whether IPv6 is enabled on this network."},
					"proto":  schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "IPv6 mode. Only `\"rdnss\"` (SLAAC + RDNSS, prefix delegation) is verified."},
					"rdnss": schema.SingleNestedAttribute{
						Optional: true, Computed: true,
						MarkdownDescription: "Prefix-delegation config, required when `proto = \"rdnss\"`.",
						Attributes: map[string]schema.Attribute{
							"pre_type":  schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: "Controller enum; `1` is the only value observed live and undocumented by TP-Link."},
							"port_uuid": schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "WAN port ID the delegation comes from — see the `omada_wan` data source."},
							"pre_id":    schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: "Sub-prefix ID this network takes from the delegation. Distinct networks need distinct IDs to each get their own /64."},
							"dns_v6":    schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "DNS handed out over RDNSS, e.g. `\"auto\"`."},
						},
					},
					"ra": schema.SingleNestedAttribute{
						Optional: true, Computed: true,
						MarkdownDescription: "Router Advertisement config that accompanies SLAAC.",
						Attributes: map[string]schema.Attribute{
							"enable":             schema.BoolAttribute{Optional: true, Computed: true},
							"preference":         schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: "RA preference; `1` (medium) observed live."},
							"valid_lifetime":     schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: "Valid lifetime in seconds."},
							"preferred_lifetime": schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: "Preferred lifetime in seconds."},
						},
					},
				},
			},

			"dhcp_enabled":    b("Enable the DHCP server on this network."),
			"dhcp_start":      schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "First address of the DHCP pool."},
			"dhcp_end":        schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Last address of the DHCP pool."},
			"dhcp_lease_time": i("DHCP lease time (minutes)."),
			"dhcp_dns_mode":   schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "DHCP DNS mode: `auto`, or `manual` to hand out `dhcp_primary_dns` and `dhcp_secondary_dns`."},
			"dhcp_gateway": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Default gateway handed to DHCP clients instead of the network's own address. Set `\"\"` to go back to that address; omit to keep what the controller has.",
			},
			"dhcp_primary_dns":   schema.StringAttribute{Optional: true, Computed: true, Validators: []validator.String{stringvalidator.LengthAtLeast(1)}, MarkdownDescription: "First DNS server when `dhcp_dns_mode = \"manual\"`. Omit to keep what the controller has; it cannot be set to an empty string."},
			"dhcp_secondary_dns": schema.StringAttribute{Optional: true, Computed: true, Validators: []validator.String{stringvalidator.LengthAtLeast(1)}, MarkdownDescription: "Second DNS server when `dhcp_dns_mode = \"manual\"`. Omit to keep what the controller has; it cannot be set to an empty string."},
			"dhcp_options": schema.ListNestedAttribute{
				MarkdownDescription: "DHCP options handed out on this network (e.g. code 138 for a controller address).",
				Optional:            true, Computed: true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"code":  schema.Int64Attribute{Required: true, MarkdownDescription: "DHCP option code."},
						"type":  schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: "Option value type."},
						"value": schema.StringAttribute{Required: true, MarkdownDescription: "Option value."},
					},
				},
			},
		},
	}
}

func (r *networkResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	if data, ok := req.ProviderData.(*providerData); ok {
		r.data = data
	} else {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("expected *providerData, got %T", req.ProviderData))
	}
}

func (r *networkResource) siteName(m networkResourceModel) string {
	if !m.Site.IsNull() && m.Site.ValueString() != "" {
		return m.Site.ValueString()
	}
	return r.data.defaultSite
}

// fieldsFrom builds the API payload from known model values.
func (r *networkResource) fieldsFrom(ctx context.Context, m networkResourceModel) (map[string]any, diag.Diagnostics) {
	var diags diag.Diagnostics
	f := map[string]any{
		"name":    m.Name.ValueString(),
		"purpose": m.Purpose.ValueString(),
		"vlan":    m.VLANID.ValueInt64(),
	}
	putBool := func(key string, v types.Bool) {
		if !v.IsNull() && !v.IsUnknown() {
			f[key] = v.ValueBool()
		}
	}
	putInt := func(key string, v types.Int64) {
		if !v.IsNull() && !v.IsUnknown() {
			f[key] = v.ValueInt64()
		}
	}
	putInt("vlanType", m.VLANType)
	putInt("application", m.Application)
	if !m.GatewaySubnet.IsNull() && !m.GatewaySubnet.IsUnknown() && m.GatewaySubnet.ValueString() != "" {
		f["gatewaySubnet"] = m.GatewaySubnet.ValueString()
	}
	if ids, d := stringSlice(ctx, m.InterfaceIDs); d == nil || !d.HasError() {
		diags.Append(d...)
		if ids != nil {
			f["interfaceIds"] = ids
		}
	}
	putBool("isolation", m.Isolation)
	putBool("allLan", m.AllLan)
	putBool("portal", m.Portal)
	putBool("rateLimit", m.RateLimit)
	putBool("qosQueueEnable", m.QosQueue)
	putBool("accessControlRule", m.AccessControlRule)
	putBool("arpDetectionEnable", m.ArpDetection)
	putBool("igmpSnoopEnable", m.IGMPSnoop)
	putBool("fastLeaveEnable", m.FastLeave)
	putBool("mldSnoopEnable", m.MLDSnoop)
	putBool("dhcpL2RelayEnable", m.DHCPL2Relay)
	if !m.DHCPGuard.IsNull() && !m.DHCPGuard.IsUnknown() {
		f["dhcpGuard"] = map[string]any{"enable": m.DHCPGuard.ValueBool()}
	}
	if !m.DHCPv6Guard.IsNull() && !m.DHCPv6Guard.IsUnknown() {
		f["dhcpv6Guard"] = map[string]any{"enable": m.DHCPv6Guard.ValueBool()}
	}
	if !m.IPv6.IsNull() && !m.IPv6.IsUnknown() {
		var iv ipv6Model
		diags.Append(m.IPv6.As(ctx, &iv, basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true, UnhandledUnknownAsEmpty: true})...)
		enable := 0
		if iv.Enable.ValueBool() {
			enable = 1
		}
		v6 := map[string]any{"enable": enable}
		if !iv.Proto.IsNull() && iv.Proto.ValueString() != "" {
			v6["proto"] = iv.Proto.ValueString()
		}
		if !iv.RDNSS.IsNull() && !iv.RDNSS.IsUnknown() {
			var rd ipv6RDNSSModel
			diags.Append(iv.RDNSS.As(ctx, &rd, basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true, UnhandledUnknownAsEmpty: true})...)
			v6["rdnss"] = map[string]any{
				"preType": rd.PreType.ValueInt64(), "portUuid": rd.PortUUID.ValueString(),
				"preId": rd.PreID.ValueInt64(), "dnsv6": rd.DNSv6.ValueString(),
			}
		}
		if !iv.RA.IsNull() && !iv.RA.IsUnknown() {
			var ra ipv6RAModel
			diags.Append(iv.RA.As(ctx, &ra, basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true, UnhandledUnknownAsEmpty: true})...)
			v6["ra"] = map[string]any{
				"enable": ra.Enable.ValueBool(), "preference": ra.Preference.ValueInt64(),
				"validLifetime": ra.ValidLifetime.ValueInt64(), "preferredLifetime": ra.PreferredLifetime.ValueInt64(),
			}
		}
		f["lanNetworkIpv6Config"] = v6
	}

	dhcp := map[string]any{}
	if !m.DHCPEnabled.IsNull() && !m.DHCPEnabled.IsUnknown() {
		dhcp["enable"] = m.DHCPEnabled.ValueBool()
	}
	if !m.DHCPStart.IsNull() && !m.DHCPStart.IsUnknown() && m.DHCPStart.ValueString() != "" {
		dhcp["ipaddrStart"] = m.DHCPStart.ValueString()
	}
	if !m.DHCPEnd.IsNull() && !m.DHCPEnd.IsUnknown() && m.DHCPEnd.ValueString() != "" {
		dhcp["ipaddrEnd"] = m.DHCPEnd.ValueString()
	}
	if !m.DHCPLeaseTime.IsNull() && !m.DHCPLeaseTime.IsUnknown() {
		dhcp["leasetime"] = m.DHCPLeaseTime.ValueInt64()
	}
	if !m.DHCPDNSMode.IsNull() && !m.DHCPDNSMode.IsUnknown() && m.DHCPDNSMode.ValueString() != "" {
		dhcp["dhcpns"] = m.DHCPDNSMode.ValueString()
	}
	for key, v := range map[string]types.String{"priDns": m.DHCPPrimaryDNS, "sndDns": m.DHCPSecondaryDNS} {
		if !v.IsNull() && !v.IsUnknown() && v.ValueString() != "" {
			dhcp[key] = v.ValueString()
		}
	}
	// "" is sent through: the client turns it into "no override".
	if !m.DHCPGateway.IsNull() && !m.DHCPGateway.IsUnknown() {
		dhcp["gateway"] = m.DHCPGateway.ValueString()
	}
	if !m.DHCPOptions.IsNull() && !m.DHCPOptions.IsUnknown() {
		var opts []dhcpOptionModel
		diags.Append(m.DHCPOptions.ElementsAs(ctx, &opts, false)...)
		list := make([]map[string]any, 0, len(opts))
		for _, o := range opts {
			list = append(list, map[string]any{
				"code": o.Code.ValueInt64(), "type": o.Type.ValueInt64(), "value": o.Value.ValueString(),
			})
		}
		dhcp["options"] = list
	}
	if len(dhcp) > 0 {
		f["dhcpSettings"] = dhcp
	}
	return f, diags
}

func (r *networkResource) apply(ctx context.Context, n *omada.Network, m *networkResourceModel) diag.Diagnostics {
	var diags diag.Diagnostics
	m.ID = types.StringValue(n.ID)
	m.Name = types.StringValue(n.Name)
	m.Purpose = types.StringValue(n.Purpose)
	m.VLANID = types.Int64Value(int64(n.VLANID))
	m.VLANType = types.Int64Value(int64(n.VLANType))
	m.Application = types.Int64Value(int64(n.Application))
	m.GatewaySubnet = types.StringValue(n.GatewaySubnet)

	m.Isolation = types.BoolValue(n.Isolation)
	m.AllLan = types.BoolValue(n.AllLan)
	m.Portal = types.BoolValue(n.Portal)
	m.RateLimit = types.BoolValue(n.RateLimit)
	m.QosQueue = types.BoolValue(n.QosQueueEnable)
	m.AccessControlRule = types.BoolValue(n.AccessControlRule)
	m.ArpDetection = types.BoolValue(n.ArpDetection)
	m.IGMPSnoop = types.BoolValue(n.IGMPSnoop)
	m.FastLeave = types.BoolValue(n.FastLeave)
	m.MLDSnoop = types.BoolValue(n.MLDSnoop)
	m.DHCPL2Relay = types.BoolValue(n.DHCPL2Relay)
	m.DHCPGuard = types.BoolValue(n.DHCPGuard.Enable)
	m.DHCPv6Guard = types.BoolValue(n.DHCPv6Guard.Enable)
	ipv6, d := ipv6ObjectValue(n.IPv6Config)
	diags.Append(d...)
	m.IPv6 = ipv6

	m.DHCPEnabled = types.BoolValue(n.DHCPSettings.Enable)
	m.DHCPStart = types.StringValue(n.DHCPSettings.IPAddrStart)
	m.DHCPEnd = types.StringValue(n.DHCPSettings.IPAddrEnd)
	m.DHCPLeaseTime = types.Int64Value(int64(n.DHCPSettings.LeaseTime))
	m.DHCPDNSMode = types.StringValue(n.DHCPSettings.DNSMode)
	m.DHCPGateway = types.StringValue(n.DHCPSettings.Gateway)
	m.DHCPPrimaryDNS = types.StringValue(n.DHCPSettings.PrimaryDNS)
	m.DHCPSecondaryDNS = types.StringValue(n.DHCPSettings.SecondaryDNS)

	ids := n.InterfaceIDs
	if ids == nil {
		ids = []string{}
	}
	list, d := stringListValue(ctx, ids)
	diags.Append(d...)
	m.InterfaceIDs = list

	elems := make([]attr.Value, 0, len(n.DHCPSettings.Options))
	for _, o := range n.DHCPSettings.Options {
		ov, d := types.ObjectValue(dhcpOptionAttrTypes, map[string]attr.Value{
			"code":  types.Int64Value(int64(o.Code)),
			"type":  types.Int64Value(int64(o.Type)),
			"value": types.StringValue(o.Value),
		})
		diags.Append(d...)
		elems = append(elems, ov)
	}
	ol, d := types.ListValue(types.ObjectType{AttrTypes: dhcpOptionAttrTypes}, elems)
	diags.Append(d...)
	m.DHCPOptions = ol
	return diags
}

// Create creates a network.
//
// An "interface" (routed) network is created through the Open API and needs its
// credentials; a "vlan" one goes through the web API. See omada.CreateNetwork.
func (r *networkResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan networkResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	siteID, err := r.data.client.ResolveSiteID(ctx, r.siteName(plan))
	if err != nil {
		resp.Diagnostics.AddError("Unable to resolve site", err.Error())
		return
	}
	fields, diags := r.fieldsFrom(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.data.client.CreateNetwork(ctx, siteID, fields)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create network", err.Error())
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, created, &plan)...)
	plan.SiteID = types.StringValue(siteID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *networkResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state networkResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	siteID := state.SiteID.ValueString()
	if siteID == "" {
		var err error
		if siteID, err = r.data.client.ResolveSiteID(ctx, r.siteName(state)); err != nil {
			resp.Diagnostics.AddError("Unable to resolve site", err.Error())
			return
		}
	}
	net, err := r.data.client.GetNetwork(ctx, siteID, state.ID.ValueString())
	if err != nil {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, net, &state)...)
	state.SiteID = types.StringValue(siteID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *networkResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan networkResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	siteID, err := r.data.client.ResolveSiteID(ctx, r.siteName(plan))
	if err != nil {
		resp.Diagnostics.AddError("Unable to resolve site", err.Error())
		return
	}
	fields, diags := r.fieldsFrom(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	updated, err := r.data.client.UpdateNetwork(ctx, siteID, plan.ID.ValueString(), fields)
	if err != nil {
		resp.Diagnostics.AddError("Unable to update network", err.Error())
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, updated, &plan)...)
	plan.SiteID = types.StringValue(siteID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *networkResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state networkResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.data.client.DeleteNetwork(ctx, state.SiteID.ValueString(), state.ID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Unable to delete network", err.Error())
	}
}

// ImportState accepts "<network_id>" or "<site_name>/<network_id>".
func (r *networkResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.SplitN(req.ID, "/", 2)
	if len(parts) == 2 {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("site"), parts[0])...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
