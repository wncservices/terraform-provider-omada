// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTLSVerification(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/info") {
			_, _ = w.Write([]byte(`{"errorCode":0,"result":{"omadacId":"abc123"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"errorCode":0,"result":{"token":"t"}}`))
	}))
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
