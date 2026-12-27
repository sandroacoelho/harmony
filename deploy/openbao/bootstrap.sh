#!/bin/sh
# Configure OpenBao to trust Keycloak-issued JWTs and to grant workers read
# access to their client's credentials. Run it once after the stack is up:
#
#   docker compose exec -T openbao sh -s < deploy/openbao/bootstrap.sh
#
# Local development only: it assumes the dev root token.
set -e

export BAO_ADDR="${BAO_ADDR:-http://127.0.0.1:8200}"
export BAO_TOKEN="${BAO_TOKEN:-harmony}"

# 1) Enable the JWT auth method (idempotent).
bao auth enable jwt 2>/dev/null || echo "jwt auth already enabled"

# 2) Trust the Keycloak realm. Keys are fetched from the in-cluster URL, while
#    the issuer we validate is the stable frontend URL stamped on every token.
bao write auth/jwt/config \
  jwks_url="http://keycloak:8081/realms/harmony/protocol/openid-connect/certs" \
  bound_issuer="http://localhost:8081/realms/harmony"

# 3) Policy: read only the per-client credential paths.
cat <<'POLICY' | bao policy write harmony-worker -
path "secret/data/harmony/*" {
  capabilities = ["read"]
}
POLICY

# 4) Role: accept tokens whose authorized party is the harmony-worker client,
#    identify the entity by its subject, and attach the policy with a short TTL.
#    The payload is piped as JSON so bound_claims is typed as a map (the CLI
#    key=value form would send it as a string and be rejected).
bao write auth/jwt/role/harmony-worker - <<'JSON'
{
  "role_type": "jwt",
  "user_claim": "sub",
  "bound_audiences": ["account"],
  "bound_claims": {"azp": "harmony-worker"},
  "token_policies": "harmony-worker",
  "token_ttl": "10m",
  "token_max_ttl": "30m"
}
JSON

echo "OpenBao JWT auth configured (role=harmony-worker, policy=harmony-worker)"
