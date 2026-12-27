// Package vault is the worker's client for the OpenBao credential registry.
// It reads short-lived, client-scoped credentials from a KV v2 mount at
// harmony/<client> just before a task runs, so no secret travels in the task
// payload or persists on disk.
//
// This increment authenticates with a token (the dev root token locally). The
// intended production path is the JWT/OIDC auth method trusting Keycloak; see
// docs/security.md.
package vault

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client talks to an OpenBao server over its HTTP API.
type Client struct {
	addr  string
	token string
	mount string
	http  *http.Client
}

// New builds a Client. mount defaults to "secret" (the KV v2 mount present in
// OpenBao dev mode).
func New(addr, token, mount string) *Client {
	if mount == "" {
		mount = "secret"
	}
	return &Client{
		addr:  strings.TrimRight(addr, "/"),
		token: token,
		mount: mount,
		http:  &http.Client{Timeout: 10 * time.Second},
	}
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
	url := fmt.Sprintf("%s/v1/%s/data/harmony/%s", c.addr, c.mount, clientID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Credentials{}, err
	}
	req.Header.Set("X-Vault-Token", c.token)

	resp, err := c.http.Do(req)
	if err != nil {
		return Credentials{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode == http.StatusNotFound {
		return Credentials{}, fmt.Errorf("no credentials provisioned at %s/harmony/%s", c.mount, clientID)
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
		return Credentials{}, fmt.Errorf("credentials at %s/harmony/%s are empty", c.mount, clientID)
	}
	return Credentials{Values: values, LeaseDuration: parsed.LeaseDuration}, nil
}
