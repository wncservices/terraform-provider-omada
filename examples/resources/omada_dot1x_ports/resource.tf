# Every switch is listed; a port in no set is not enforced.
resource "omada_dot1x_ports" "this" {
  switches = {
    "00-00-5E-00-53-01" = {
      dot1x_ports  = [2] # a laptop
      hybrid_ports = [3] # 802.1X, then MAC authentication
      mab_ports    = [4] # a printer
    }
    "00-00-5E-00-53-02" = {}
  }
}
