// Package vault is the worker's client for the OpenBao credential registry.
// It reads short-lived, client-scoped credentials from a KV v2 mount at
// harmony/<client> just before a task runs, so no secret travels in the task
// payload or persists on disk.
//
// Two auth methods are supported:
//   - "token": a static token (the dev root token locally).
//   - "jwt":   the worker obtains a Keycloak service-account token
//     (client_credentials) and exchanges it at OpenBao's JWT auth method for a
//     short-lived, policy-scoped token. This is the production path and keeps
//     Keycloak as the single identity plane.
package vault

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Config configures a Client.
type Config struct {
	Addr  string // OpenBao address, e.g. http://openbao:8200
	Mount string // KV v2 mount, defaults to "secret"
	Mode  string // "token" or "jwt"

	// token mode
	Token string

	// jwt mode
	TokenURL     string // Keycloak token endpoint
	ClientID     string
	ClientSecret string
	Role         string // OpenBao JWT role to log in as
}

// Client talks to an OpenBao server over its HTTP API.
type Client struct {
	cfg   Config
	httpc *http.Client

	mu        sync.Mutex
	cachedTok string
	cachedExp time.Time
}

// New builds a Client. Mount defaults to "secret".
func New(cfg Config) *Client {
	if cfg.Mount == "" {
		cfg.Mount = "secret"
	}
	cfg.Addr = strings.TrimRight(cfg.Addr, "/")
	if cfg.Mode == "" {
		cfg.Mode = "token"
	}
	return &Client{cfg: cfg, httpc: &http.Client{Timeout: 10 * time.Second}}
}

// Credentials holds the secret values provisioned for a client plus the lease
// duration reported by OpenBao (0 for static KV secrets).
type Credentials struct {
	Values        map[string]string
	LeaseDuration int
}

// Keys returns the credential names (never the values), for safe logging.
func (c Credentials) Keys() []string {
	keys := make([]string, 0, len(c.Values))
	for k := range c.Values {
		keys = append(keys, k)
	}
	return keys
}

// FetchClientCredentials reads the KV v2 secret at <mount>/data/harmony/<client>.
// A missing path is returned as an error so a task without provisioned
// credentials is not executed blindly.
func (c *Client) FetchClientCredentials(ctx context.Context, clientID string) (Credentials, error) {
	token, err := c.vaultToken(ctx)
	if err != nil {
		return Credentials{}, err
	}

	readURL := fmt.Sprintf("%s/v1/%s/data/harmony/%s", c.cfg.Addr, c.cfg.Mount, clientID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, readURL, nil)
	if err != nil {
		return Credentials{}, err
	}
	req.Header.Set("X-Vault-Token", token)

	resp, err := c.httpc.Do(req)
	if err != nil {
		return Credentials{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode == http.StatusNotFound {
		return Credentials{}, fmt.Errorf("no credentials provisioned at %s/harmony/%s", c.cfg.Mount, clientID)
	}
	if resp.StatusCode != http.StatusOK {
		return Credentials{}, fmt.Errorf("openbao read failed (%s): %s", resp.Status, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		Data struct {
			Data map[string]any `json:"data"`
		} `json:"data"`
		LeaseDuration int `json:"lease_duration"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Credentials{}, fmt.Errorf("decode openbao response: %w", err)
	}

	values := make(map[string]string, len(parsed.Data.Data))
	for k, v := range parsed.Data.Data {
		values[k] = fmt.Sprint(v)
	}
	if len(values) == 0 {
		return Credentials{}, fmt.Errorf("credentials at %s/harmony/%s are empty", c.cfg.Mount, clientID)
	}
	return Credentials{Values: values, LeaseDuration: parsed.LeaseDuration}, nil
}

// vaultToken returns a valid OpenBao token for the configured auth method,
// logging in (and caching) as needed in jwt mode.
func (c *Client) vaultToken(ctx context.Context) (string, error) {
	if c.cfg.Mode != "jwt" {
		return c.cfg.Token, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cachedTok != "" && time.Now().Before(c.cachedExp) {
		return c.cachedTok, nil
	}

	kcToken, err := c.keycloakToken(ctx)
	if err != nil {
		return "", fmt.Errorf("keycloak token: %w", err)
	}
	token, ttl, err := c.openbaoJWTLogin(ctx, kcToken)
	if err != nil {
		return "", fmt.Errorf("openbao jwt login: %w", err)
	}
	c.cachedTok = token
	c.cachedExp = time.Now().Add(time.Duration(ttl)*time.Second - 30*time.Second)
	return token, nil
}

// keycloakToken obtains a service-account access token via client_credentials.
func (c *Client) keycloakToken(ctx context.Context) (string, error) {
	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {c.cfg.ClientID},
		"client_secret": {c.cfg.ClientSecret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var parsed struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	if parsed.AccessToken == "" {
		return "", fmt.Errorf("empty access_token")
	}
	return parsed.AccessToken, nil
}

// openbaoJWTLogin exchanges a Keycloak token for an OpenBao token via the JWT
// auth method, returning the token and its TTL in seconds.
func (c *Client) openbaoJWTLogin(ctx context.Context, jwt string) (string, int, error) {
	payload, _ := json.Marshal(map[string]string{"role": c.cfg.Role, "jwt": jwt})
	loginURL := c.cfg.Addr + "/v1/auth/jwt/login"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, loginURL, strings.NewReader(string(payload)))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpc.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var parsed struct {
		Auth struct {
			ClientToken   string `json:"client_token"`
			LeaseDuration int    `json:"lease_duration"`
		} `json:"auth"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", 0, err
	}
	if parsed.Auth.ClientToken == "" {
		return "", 0, fmt.Errorf("empty client_token")
	}
	ttl := parsed.Auth.LeaseDuration
	if ttl <= 0 {
		ttl = 300
	}
	return parsed.Auth.ClientToken, ttl, nil
}
