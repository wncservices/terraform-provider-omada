# One SSID, many passphrases: a shared key for students with no VLAN (they land
# on the SSID's own network) and a key per staff member on VLAN 106.
#
# key is a Terraform write-only attribute: sent on apply, never stored in state
# or plan. Source it from an ephemeral value; do not hard-code it.
resource "omada_ppsk_profile" "school" {
  name = "school"

  entry {
    name         = "students"
    key          = var.student_key
    key_revision = 1 # increment whenever the key changes
  }

  entry {
    name         = "alice"
    key          = var.staff_keys["alice"]
    key_revision = 1
    vlan_id      = 106
  }
}

resource "omada_wireless_network" "school" {
  wlan_group_id   = var.wlan_group_id
  name            = "school"
  band            = 3 # 2.4 + 5 GHz: PPSK cannot use WPA3, so no 6 GHz
  security        = 4 # PPSK without RADIUS
  ppsk_profile_id = omada_ppsk_profile.school.id
}
