# Permit the management VLAN to reach the services VLAN (gateway ACL).
resource "omada_firewall_acl" "mgmt_to_services" {
  name            = "MGMT to Services"
  policy          = "permit"
  protocols       = [256] # all
  source_ids      = [omada_network.mgmt.id]
  destination_ids = [omada_network.services.id]

  direction = {
    lan_to_lan = true
  }
}

# Stop IoT devices opening connections to the default LAN, while replies to
# connections the default LAN opened to them still pass.
resource "omada_firewall_acl" "iot_to_default" {
  name              = "IoT to Default: new only"
  policy            = "deny"
  source_ids        = [omada_network.iot.id]
  destination_ids   = [omada_network.default.id]
  connection_states = ["new"]
}
