// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

// Package omada is a thin client for the reverse-engineered TP-Link Omada
// controller web API (/api/v2/...), as used by the controller UI itself.
//
// It is verified against Omada v6 software/hardware (OC200/OC300) controllers.
// TP-Link publishes no documentation for this API; endpoint and payload shapes
// were derived from the controller UI. See the package README for references.
package omada

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Client is a stateful client for a single Omada controller. It is safe for
// concurrent use: the login mutex serialises (re-)authentication.
type Client struct {
	baseURL  string
	username string
	password string

	http *http.Client
	mu   sync.Mutex // guards omadacID + token + TOTP state during (re-)login

	// settingsMu serialises UpdateSetting's read-modify-write. Two resources can
	// manage the same document (omada_dot1x and omada_dot1x_ports), and Terraform
	// applies them concurrently.
	settingsMu sync.Mutex

	omadacID string // controller id, prefixes every /api/v2 path
	token    string // CSRF token, sent as the Csrf-Token header

	// totp is the parsed authenticator secret used to answer a two-factor
	// challenge at login (see totp.go). Nil when the account is not subject to
	// 2FA, which is the common case. lastTOTPCode is the code most recently
	// sent, kept so a re-login never replays one.
	totp         *totpConfig
	lastTOTPCode string

	// openAPI holds the separate client-credentials used by the controller's
	// Open API (see openapi.go). Nil when none were configured, in which case
	// the handful of operations that need it fail with a message saying so.
	openAPI *openAPIAuth

	// preferOpenAPI routes the resources that have been moved to the Open API
	// (see surface.go) there instead of to the web API. It only takes effect
	// when Open API credentials are configured too.
	preferOpenAPI bool

	// userSites is set once the controller has answered the classic `/sites`
	// list with "Unsupported request path" (6.4+), so ListSites goes straight
	// to `/user/sites` from then on (see sites.go).
	userSites atomic.Bool
}

// APIResponse is the standard envelope returned by every controller endpoint.
type APIResponse struct {
	ErrorCode int             `json:"errorCode"`
	Msg       string          `json:"msg"`
	Result    json.RawMessage `json:"result"`
}

// PaginatedResult wraps list endpoints that page their data.
type PaginatedResult struct {
	TotalRows   int             `json:"totalRows"`
	CurrentPage int             `json:"currentPage"`
	CurrentSize int             `json:"currentSize"`
	Data        json.RawMessage `json:"data"`
}

// APIError is returned when the controller responds with a non-zero errorCode.
type APIError struct {
	Code int
	Msg  string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("omada api error %d: %s", e.Code, e.Msg)
}

// errSessionExpired is the controller errorCode signalling an expired session.
// -1200 (session timeout) and -1400/-1401 (token invalid) are treated as such.
func isSessionExpired(code int) bool {
	switch code {
	case -1200, -1400, -1401:
		return true
	default:
		return false
	}
}

// Config is the full set of connection settings for a Client. Only URL,
// Username and Password are always needed; the rest cover controllers that
// enforce two-factor authentication or capabilities served only by the Open API.
type Config struct {
	URL      string
	Username string
	Password string

	// TOTPSecret is the authenticator-app secret for an account subject to
	// two-factor authentication — either the bare base32 secret or the whole
	// `otpauth://` URL from the controller's enrolment QR code. Empty when the
	// account does not use 2FA.
	TOTPSecret string

	OpenAPIClientID     string
	OpenAPIClientSecret string

	// PreferOpenAPI sends the resources that have an Open API mapping to the
	// Open API rather than the web API. Needs the Open API credentials above.
	PreferOpenAPI bool

	SkipTLSVerify bool

	// CACertificate, when set, is the PEM the controller's certificate must
	// chain to, in place of the system trust store. The controller's own
	// certificate can be given here too: an exact match is accepted whatever
	// names it carries, unless TLSServerName is set.
	CACertificate string
	// TLSServerName is the name the certificate is checked against when it
	// does not carry the host in URL.
	TLSServerName string
}

// NewClient builds a client and performs the initial info + login handshake.
func NewClient(ctx context.Context, rawURL, username, password string, skipTLSVerify bool) (*Client, error) {
	return NewClientWithConfig(ctx, Config{
		URL: rawURL, Username: username, Password: password, SkipTLSVerify: skipTLSVerify,
	})
}

// NewClientWithOpenAPI is NewClient plus the Open API client-credentials. Pass
// empty strings for those to leave the Open API unconfigured.
func NewClientWithOpenAPI(ctx context.Context, rawURL, username, password, openAPIClientID, openAPIClientSecret string, skipTLSVerify bool) (*Client, error) {
	return NewClientWithConfig(ctx, Config{
		URL: rawURL, Username: username, Password: password,
		OpenAPIClientID: openAPIClientID, OpenAPIClientSecret: openAPIClientSecret,
		SkipTLSVerify: skipTLSVerify,
	})
}

// NewClientWithConfig builds a client from the full configuration and performs
// the initial info + login handshake.
func NewClientWithConfig(ctx context.Context, cfg Config) (*Client, error) {
	rawURL, username, password := cfg.URL, cfg.Username, cfg.Password
	openAPIClientID, openAPIClientSecret := cfg.OpenAPIClientID, cfg.OpenAPIClientSecret

	base := strings.TrimRight(rawURL, "/")
	if _, err := url.Parse(base); err != nil {
		return nil, fmt.Errorf("invalid controller url %q: %w", rawURL, err)
	}

	tlsConfig, err := tlsConfigFor(cfg)
	if err != nil {
		return nil, err
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("creating cookie jar: %w", err)
	}

	transport := &http.Transport{TLSClientConfig: tlsConfig}

	c := &Client{
		baseURL:  base,
		username: username,
		password: password,
		http: &http.Client{
			Jar:       jar,
			Transport: transport,
			Timeout:   30 * time.Second,
		},
	}

	if openAPIClientID != "" || openAPIClientSecret != "" {
		c.openAPI = &openAPIAuth{clientID: openAPIClientID, clientSecret: openAPIClientSecret}
	}
	c.preferOpenAPI = cfg.PreferOpenAPI

	// Parse the secret up front: a typo should fail with "that is not a base32
	// secret", not as a rejected code that eats one of the account's attempts.
	if cfg.TOTPSecret != "" {
		totp, err := parseTOTPSecret(cfg.TOTPSecret)
		if err != nil {
			return nil, err
		}
		c.totp = totp
	}

	if err := c.login(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

func tlsConfigFor(cfg Config) (*tls.Config, error) {
	out := &tls.Config{InsecureSkipVerify: cfg.SkipTLSVerify, ServerName: cfg.TLSServerName} //nolint:gosec // self-signed controller certs are the norm; gated by skip_tls_verify
	if cfg.SkipTLSVerify && (cfg.CACertificate != "" || cfg.TLSServerName != "") {
		return nil, fmt.Errorf("a CA certificate or TLS server name was given together with skip_tls_verify, which would ignore it")
	}
	if cfg.CACertificate == "" {
		return out, nil
	}
	out.RootCAs = x509.NewCertPool()
	if !out.RootCAs.AppendCertsFromPEM([]byte(cfg.CACertificate)) {
		return nil, fmt.Errorf("the CA certificate holds no PEM certificate")
	}
	// A name given explicitly is always checked, so there is nothing to relax.
	if cfg.TLSServerName != "" {
		return out, nil
	}

	controllerURL, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("invalid controller url %q: %w", cfg.URL, err)
	}
	// crypto/tls has no hook that can accept a certificate its own verification
	// refuses, so that is turned off and verifyPinnedOrChain does all of it.
	out.InsecureSkipVerify = true
	out.VerifyConnection = verifyPinnedOrChain(out.RootCAs, pemCertificates(cfg.CACertificate), controllerURL.Hostname())
	return out, nil
}

// verifyPinnedOrChain accepts a server certificate that is byte-for-byte one of
// pinned and within its validity dates. The certificate controllers ship with
// (CN=localhost, no subject alternative name) can only be verified this way: no
// host name matches it. Any other certificate gets the verification crypto/tls
// does by default, of both chain and host name.
func verifyPinnedOrChain(roots *x509.CertPool, pinned [][]byte, urlHost string) func(tls.ConnectionState) error {
	return func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return errors.New("the controller sent no TLS certificate")
		}
		leaf := cs.PeerCertificates[0]
		now := time.Now()

		for _, raw := range pinned {
			if !bytes.Equal(raw, leaf.Raw) {
				continue
			}
			if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
				return &tls.CertificateVerificationError{
					UnverifiedCertificates: cs.PeerCertificates,
					Err: x509.CertificateInvalidError{
						Cert: leaf, Reason: x509.Expired,
						Detail: fmt.Sprintf("current time %s is outside %s to %s", now.Format(time.RFC3339),
							leaf.NotBefore.Format(time.RFC3339), leaf.NotAfter.Format(time.RFC3339)),
					},
				}
			}
			return nil
		}

		// ServerName is empty when the host is an IP address, and Verify skips
		// the host check for an empty name, so fall back to the URL's host and
		// refuse when that is empty too.
		host := cs.ServerName
		if host == "" {
			host = urlHost
		}
		if host == "" {
			return errors.New("no host name to check the controller's TLS certificate against")
		}
		intermediates := x509.NewCertPool()
		for _, cert := range cs.PeerCertificates[1:] {
			intermediates.AddCert(cert)
		}
		if _, err := leaf.Verify(x509.VerifyOptions{
			Roots: roots, Intermediates: intermediates, DNSName: host, CurrentTime: now,
		}); err != nil {
			return &tls.CertificateVerificationError{UnverifiedCertificates: cs.PeerCertificates, Err: err}
		}
		return nil
	}
}

// pemCertificates returns the DER bytes of every certificate in a PEM bundle.
func pemCertificates(bundle string) [][]byte {
	var out [][]byte
	for rest := []byte(bundle); ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return out
		}
		if block.Type == "CERTIFICATE" {
			out = append(out, block.Bytes)
		}
	}
}

// OmadacID returns the controller's own id, the one that prefixes every
// /api/v2 path. NewClient logs in before returning, so it is always populated.
//
// Controller-scoped resources use it as their Terraform id: there is one such
// document per controller, and this says which controller it came from.
func (c *Client) OmadacID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.omadacID
}

// RawList fetches a list endpoint and returns each item as a raw map, paging
// across all results. Used by resources that manage a subset of a complex
// object's fields and must preserve the rest (read-modify-write on update).
// `path` is the bare endpoint (no pagination query — that is added per page).
func (c *Client) RawList(ctx context.Context, path string) ([]map[string]any, error) {
	return listAll[map[string]any](ctx, c, "items", path)
}

// RawByID returns the raw map for a single item (by its id field) from a list.
func (c *Client) RawByID(ctx context.Context, path, idKey, id string) (map[string]any, error) {
	items, err := c.RawList(ctx, path)
	if err != nil {
		return nil, err
	}
	for _, m := range items {
		if s, _ := m[idKey].(string); s == id {
			return m, nil
		}
	}
	return nil, fmt.Errorf("item %q not found at %s", id, path)
}

// Do performs an authenticated request against /{omadacId}/api/v2 + path,
// unmarshalling result into out. It transparently re-logs-in once if the
// session has expired.
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	if err := c.do(ctx, method, path, body, out, true); err != nil {
		return err
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, path string, body, out any, retry bool) error {
	c.mu.Lock()
	omadacID, token := c.omadacID, c.token
	c.mu.Unlock()

	endpoint := fmt.Sprintf("%s/%s/api/v2%s", c.baseURL, omadacID, path)

	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshalling request body: %w", err)
		}
		reader = bytes.NewReader(buf)
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return fmt.Errorf("building request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Csrf-Token", token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("reading response: %w", err)
	}

	var env APIResponse
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("decoding response envelope (%s %s, http %d): %w", method, path, resp.StatusCode, err)
	}

	if isSessionExpired(env.ErrorCode) && retry {
		if err := c.login(ctx); err != nil {
			return fmt.Errorf("re-login after expired session: %w", err)
		}
		return c.do(ctx, method, path, body, out, false)
	}

	if env.ErrorCode != 0 {
		return &APIError{Code: env.ErrorCode, Msg: env.Msg}
	}

	if out != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return fmt.Errorf("decoding result (%s %s): %w", method, path, err)
		}
	}
	return nil
}
