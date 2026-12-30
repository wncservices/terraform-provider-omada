# Site-wide 802.1X port authentication.
#
# Enabling this disconnects any wired client that cannot authenticate against
# the RADIUS server — which can include the controller itself if it sits behind
# an affected switch port. The ports that enforce it are `omada_dot1x_ports`, and
# enabling needs a `radius_profile_id`.
resource "omada_dot1x" "this" {
  enable      = false
  vlan_assign = false
}
