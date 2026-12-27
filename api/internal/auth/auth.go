// Package auth validates OIDC bearer tokens issued by Keycloak.
package auth

import (
	"context"
	"fmt"

	"github.com/coreos/go-oidc/v3/oidc"
)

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

// Verify checks the token and returns its subject (sub claim).
func (v *Verifier) Verify(ctx context.Context, raw string) (string, error) {
	tok, err := v.v.Verify(ctx, raw)
	if err != nil {
		return "", err
	}
	return tok.Subject, nil
}
