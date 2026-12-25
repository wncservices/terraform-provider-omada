variable "iot_wifi_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "omada_wireless_network" "iot" {
  wlan_group_id = omada_wlan_group.iot.id
  name          = "IoT"
  psk           = var.iot_wifi_password
  psk_revision  = 1 # increment whenever the password changes
  vlan_enable   = true
  vlan_id       = 30
}

# WPA-Enterprise: clients authenticate against a RADIUS profile.
resource "omada_wireless_network" "corp" {
  wlan_group_id     = omada_wlan_group.iot.id
  name              = "Example-Corp"
  security          = 2
  radius_profile_id = omada_radius_profile.example.id
}
