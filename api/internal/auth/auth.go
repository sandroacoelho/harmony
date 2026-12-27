// Package auth validates OIDC bearer tokens issued by Keycloak.
package auth

import (
	"context"
	"fmt"
	"slices"

	"github.com/coreos/go-oidc/v3/oidc"
)

// Identity is the authenticated caller derived from a verified token: its
// subject, username, realm roles and the clients (tenants) it may access.
type Identity struct {
	Subject  string
	Username string
	Roles    []string
	Clients  []string
}

// IsAdmin reports whether the caller holds the admin role, which grants access
// across all clients.
func (i *Identity) IsAdmin() bool { return i.HasRole("admin") }

// HasRole reports whether the caller holds the named realm role.
func (i *Identity) HasRole(role string) bool { return slices.Contains(i.Roles, role) }

// CanAccessClient reports whether the caller may act on the given client.
// Admins may access any client; everyone else only their bound clients.
func (i *Identity) CanAccessClient(clientID string) bool {
	return i.IsAdmin() || slices.Contains(i.Clients, clientID)
}

// Verifier checks bearer tokens against a realm's signing keys.
type Verifier struct {
	v *oidc.IDTokenVerifier
}

// New builds a Verifier. issuer is the expected token issuer (the iss claim).
// discoveryURL, when non-empty and different from issuer, is where the realm
// metadata and keys are fetched from — useful when the issuer host is not
// reachable from this process (e.g. localhost vs an in-cluster service name).
func New(ctx context.Context, issuer, discoveryURL string) (*Verifier, error) {
	providerURL := issuer
	if discoveryURL != "" && discoveryURL != issuer {
		providerURL = discoveryURL
		ctx = oidc.InsecureIssuerURLContext(ctx, issuer)
	}
	provider, err := oidc.NewProvider(ctx, providerURL)
	if err != nil {
		return nil, fmt.Errorf("oidc discovery: %w", err)
	}
	// Keycloak access tokens do not carry the UI client as their audience, so we
	// validate signature, issuer and expiry and skip the client-ID (aud) check.
	return &Verifier{v: provider.Verifier(&oidc.Config{SkipClientIDCheck: true})}, nil
}

// Verify checks the token and returns the authenticated identity: subject,
// username, realm roles and the clients it may access. Roles come from
// Keycloak's realm_access.roles; the client binding comes from a "client"
// (single) or "clients" (list) claim populated by a user-attribute mapper.
func (v *Verifier) Verify(ctx context.Context, raw string) (*Identity, error) {
	tok, err := v.v.Verify(ctx, raw)
	if err != nil {
		return nil, err
	}
	var claims struct {
		PreferredUsername string `json:"preferred_username"`
		RealmAccess       struct {
			Roles []string `json:"roles"`
		} `json:"realm_access"`
		Client  string   `json:"client"`
		Clients []string `json:"clients"`
	}
	if err := tok.Claims(&claims); err != nil {
		return nil, fmt.Errorf("decode claims: %w", err)
	}
	clients := claims.Clients
	if claims.Client != "" && !slices.Contains(clients, claims.Client) {
		clients = append(clients, claims.Client)
	}
	return &Identity{
		Subject:  tok.Subject,
		Username: claims.PreferredUsername,
		Roles:    claims.RealmAccess.Roles,
		Clients:  clients,
	}, nil
}
