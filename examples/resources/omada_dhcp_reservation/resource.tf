# Pin a client to a fixed address.
#
# The MAC may be written with any separator and in either case.
resource "omada_dhcp_reservation" "homeassistant" {
  network_id = "692c13f575ee724076c80d2e"
  mac        = "DC-A6-32-81-56-08"
  ip         = "10.10.20.10"
  name       = "homeassistant"
}
