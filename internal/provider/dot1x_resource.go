// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/wncservices/terraform-provider-omada/internal/omada"
)

// omada_dot1x manages site-wide 802.1X port authentication
// (Settings -> Authentication -> 802.1X).
//
// This is the site-level switch and its global options. The RADIUS server it
// authenticates against is a separate object (`omada_radius_profile`), and the
// ports that enforce it are `omada_dot1x_ports`, a second view of the same
// document.
func NewDot1XResource() resource.Resource {
	return newSettingsResource(settingsSpec{
		typeName: "dot1x",
		doc:      omada.Dot1XSetting,
		desc: "Manages site-wide 802.1X port authentication.\n\n" +
			"This is a singleton per site — import it with the site name rather than creating it. " +
			"Attributes left unset are not written and keep whatever the controller already has.\n\n" +
			"Which switch ports enforce it is managed by `omada_dot1x_ports`; an update here " +
			"keeps the current selection. Enabling needs `radius_profile_id`.\n\n" +
			"~> **Enforcing 802.1X can lock wired clients off the network.** A device that cannot " +
			"authenticate on an enforced port loses its connection, which on an uplink can include " +
			"the path to the controller itself.",
		fields: []settingField{
			{"enable", "enable", kindBool, "Enable 802.1X authentication site-wide."},
			{"auth_mode", "authMode", kindInt, "Authentication mode (controller enum; `1` is the default)."},
			{"auth_type", "authType", kindInt, "Authentication type (controller enum; `1` is the default)."},
			{"mac_format", "macFormat", kindInt, "MAC address format used towards the RADIUS server (controller enum)."},
			{"vlan_assign", "vlanAssign", kindBool, "Allow RADIUS to assign the client's VLAN."},
			{"radius_profile_id", "radiusProfileId", kindString, "The `omada_radius_profile` switches authenticate against. Required to enable."},
			{"nas_id", "nasId", kindString, "NAS identifier sent to the RADIUS server, 1 to 31 characters."},
		},
	})
}
