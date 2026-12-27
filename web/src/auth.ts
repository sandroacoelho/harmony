import { UserManager, WebStorageStateStore, type User } from 'oidc-client-ts'

const authority = import.meta.env.VITE_OIDC_AUTHORITY as string | undefined
const clientId = (import.meta.env.VITE_OIDC_CLIENT_ID as string | undefined) ?? 'harmony-web'

// Authentication is enabled only when an OIDC authority is configured, so the
// UI still runs against the core profile (no Keycloak) without a login.
export const authEnabled = Boolean(authority)

const manager: UserManager | null = authEnabled
  ? new UserManager({
      authority: authority as string,
      client_id: clientId,
      redirect_uri: window.location.origin + '/',
      post_logout_redirect_uri: window.location.origin + '/',
      response_type: 'code',
      scope: 'openid profile email',
      userStore: new WebStorageStateStore({ store: window.localStorage }),
      automaticSilentRenew: true,
    })
  : null

// initAuth completes a redirect callback if present, returns the signed-in user,
// or starts a login redirect when there is no valid session.
export async function initAuth(): Promise<User | null> {
  if (!manager) return null
  const params = new URLSearchParams(window.location.search)
  if (params.has('code') && params.has('state')) {
    const user = await manager.signinRedirectCallback()
    window.history.replaceState({}, document.title, window.location.pathname)
    return user
  }
  const user = await manager.getUser()
  if (user && !user.expired) return user
  await manager.signinRedirect()
  return null
}

export async function getAccessToken(): Promise<string | null> {
  if (!manager) return null
  const user = await manager.getUser()
  return user?.access_token ?? null
}

export async function logout(): Promise<void> {
  if (manager) await manager.signoutRedirect()
}

export function currentUserName(user: User | null): string {
  const p = user?.profile
  return (p?.preferred_username as string) ?? (p?.name as string) ?? 'user'
}

// Identity is the role/tenant view of the signed-in user, read from the access
// token so the UI can mirror what the API enforces.
export interface Identity {
  username: string
  roles: string[]
  clients: string[]
  isAdmin: boolean
}

function decodeJwt(token: string): Record<string, unknown> {
  const part = token.split('.')[1] ?? ''
  const json = atob(part.replace(/-/g, '+').replace(/_/g, '/'))
  return JSON.parse(decodeURIComponent(escape(json)))
}

// identityFromUser derives roles and client bindings from the access token.
// Returns null when there is no token (core profile), leaving the UI open.
export function identityFromUser(user: User | null): Identity | null {
  if (!user?.access_token) return null
  try {
    const c = decodeJwt(user.access_token)
    const realm = c.realm_access as { roles?: string[] } | undefined
    const roles = realm?.roles ?? []
    const clients: string[] = []
    if (typeof c.client === 'string' && c.client) clients.push(c.client)
    if (Array.isArray(c.clients)) clients.push(...(c.clients as string[]))
    return {
      username: (c.preferred_username as string) ?? 'user',
      roles,
      clients,
      isAdmin: roles.includes('admin'),
    }
  } catch {
    return null
  }
}
