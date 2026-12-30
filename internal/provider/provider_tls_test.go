// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// A name to expect in the certificate asks for verification on its own, so an
// untrusted certificate must be refused before the password is sent.
func TestAccProviderTLSServerNameVerifies(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("a request reached a controller whose certificate is not trusted")
		http.Error(w, "", http.StatusTeapot)
	}))
	defer srv.Close()

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
provider "omada" {
  url             = %q
  username        = "admin"
  password        = "example-password"
  tls_server_name = "example.com"
}
data "omada_sites" "all" {}
`, srv.URL),
			ExpectError: regexp.MustCompile(`(?i)certificate`),
		}},
	})
}
