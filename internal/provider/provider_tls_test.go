// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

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

// The certificate controllers ship with names no host, so giving it as
// ca_certificate only works because that exact certificate is accepted.
func TestAccProviderCACertificatePinsFactoryCertificate(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewUnstartedServer(newMockController(t).Config.Handler)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}} //nolint:gosec // test server
	srv.StartTLS()
	defer srv.Close()

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
provider "omada" {
  url            = %q
  username       = "admin"
  password       = "example-password"
  ca_certificate = %q
}
data "omada_sites" "all" {}
`, srv.URL, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
			Check: resource.TestCheckResourceAttrSet("data.omada_sites.all", "sites.#"),
		}},
	})
}
