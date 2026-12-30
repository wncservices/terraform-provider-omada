// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func fakeControllerInfoAndLogin(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/api/info") {
		_, _ = w.Write([]byte(`{"errorCode":0,"result":{"omadacId":"abc123"}}`))
		return
	}
	_, _ = w.Write([]byte(`{"errorCode":0,"result":{"token":"t"}}`))
}

func TestTLSVerification(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(fakeControllerInfoAndLogin))
	defer srv.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))

	for name, tc := range map[string]struct {
		cfg     Config
		wantErr string
	}{
		"trusted certificate":  {cfg: Config{CACertificate: ca}},
		"matching server name": {cfg: Config{CACertificate: ca, TLSServerName: "example.com"}},
		"wrong server name":    {cfg: Config{CACertificate: ca, TLSServerName: "wrong.invalid"}, wantErr: "wrong.invalid"},
		"untrusted":            {cfg: Config{}, wantErr: "certificate"},
		"not PEM":              {cfg: Config{CACertificate: "nonsense"}, wantErr: "no PEM certificate"},
		"contradiction":        {cfg: Config{CACertificate: ca, SkipTLSVerify: true}, wantErr: "skip_tls_verify"},
		"name without verify":  {cfg: Config{TLSServerName: "example.com", SkipTLSVerify: true}, wantErr: "skip_tls_verify"},
	} {
		t.Run(name, func(t *testing.T) {
			tc.cfg.URL, tc.cfg.Username, tc.cfg.Password = srv.URL, "user", "example-password"
			_, err := NewClientWithConfig(context.Background(), tc.cfg)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("error = %v, want one mentioning %q", err, tc.wantErr)
			}
		})
	}
}

type testCert struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func (c testCert) pem() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.cert.Raw}))
}

// newTestCert issues a certificate from parent, or a self-signed one when
// parent is nil. Without edits it has the shape of the certificate an OC200
// ships with: CN=localhost, CA:TRUE and no subject alternative name.
func newTestCert(t *testing.T, parent *testCert, edit func(*x509.Certificate)) testCert {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	if edit != nil {
		edit(tmpl)
	}
	issuer, issuerKey := tmpl, key
	if parent != nil {
		issuer, issuerKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, issuer, &key.PublicKey, issuerKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return testCert{cert: cert, key: key}
}

// The server is reached by IP address, as controllers usually are, so these
// cases also cover the host check for a name that is never sent as SNI.
func TestTLSPinnedCertificate(t *testing.T) {
	factory := newTestCert(t, nil, nil)
	other := newTestCert(t, nil, nil)
	expired := newTestCert(t, nil, func(c *x509.Certificate) {
		c.NotBefore, c.NotAfter = time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour)
	})
	future := newTestCert(t, nil, func(c *x509.Certificate) {
		c.NotBefore, c.NotAfter = time.Now().Add(time.Hour), time.Now().Add(2*time.Hour)
	})

	root := newTestCert(t, nil, func(c *x509.Certificate) { c.Subject.CommonName = "root" })
	intermediate := newTestCert(t, &root, func(c *x509.Certificate) { c.Subject.CommonName = "intermediate" })
	goodLeaf := newTestCert(t, &intermediate, func(c *x509.Certificate) {
		c.IsCA, c.IPAddresses = false, []net.IP{net.IPv4(127, 0, 0, 1)}
	})
	wrongIPLeaf := newTestCert(t, &intermediate, func(c *x509.Certificate) {
		c.IsCA, c.IPAddresses = false, []net.IP{net.IPv4(192, 0, 2, 1)}
	})
	noSANLeaf := newTestCert(t, &intermediate, func(c *x509.Certificate) { c.IsCA = false })

	for name, tc := range map[string]struct {
		served     []testCert
		ca         string
		serverName string
		wantErr    string
	}{
		"pinned without SAN":           {served: []testCert{factory}, ca: factory.pem()},
		"pinned, second in the bundle": {served: []testCert{factory}, ca: other.pem() + factory.pem()},
		"other certificate without SAN": {
			served: []testCert{other}, ca: factory.pem(), wantErr: "certificate",
		},
		"pinned certificate sent only as an extra": {
			served: []testCert{other, factory}, ca: factory.pem(), wantErr: "certificate",
		},
		"pinned but expired":       {served: []testCert{expired}, ca: expired.pem(), wantErr: "expired"},
		"pinned but not yet valid": {served: []testCert{future}, ca: future.pem(), wantErr: "not yet valid"},
		"pinned, but an explicit name is still checked": {
			served: []testCert{factory}, ca: factory.pem(), serverName: "localhost", wantErr: "Common Name",
		},
		"issued by the CA for this address": {
			served: []testCert{goodLeaf, intermediate}, ca: root.pem(),
		},
		"issued by the CA for another address": {
			served: []testCert{wrongIPLeaf, intermediate}, ca: root.pem(), wantErr: "192.0.2.1",
		},
		"issued by the CA without SAN": {
			served: []testCert{noSANLeaf, intermediate}, ca: root.pem(), wantErr: "IP SANs",
		},
		"issued by another CA": {
			served: []testCert{goodLeaf, intermediate}, ca: other.pem(), wantErr: "unknown authority",
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewUnstartedServer(http.HandlerFunc(fakeControllerInfoAndLogin))
			srv.Config.ErrorLog = log.New(io.Discard, "", 0) // refused handshakes are expected
			chain := tls.Certificate{PrivateKey: tc.served[0].key}
			for _, c := range tc.served {
				chain.Certificate = append(chain.Certificate, c.cert.Raw)
			}
			srv.TLS = &tls.Config{Certificates: []tls.Certificate{chain}} //nolint:gosec // test server
			srv.StartTLS()
			defer srv.Close()

			_, err := NewClientWithConfig(context.Background(), Config{
				URL: srv.URL, Username: "user", Password: "example-password",
				CACertificate: tc.ca, TLSServerName: tc.serverName,
			})
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("error = %v, want one mentioning %q", err, tc.wantErr)
			}
		})
	}
}
