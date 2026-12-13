import type {
  AuthSession,
  Membership,
  MyPermissions,
  TenantSummary,
} from '@/services/auth/schemas';

export const ACME: TenantSummary = {
  id: '11111111-1111-4111-8111-111111111111',
  name: 'Acme Traders',
  slug: 'acme',
  status: 'active',
};

export const BETA: TenantSummary = {
  id: '22222222-2222-4222-8222-222222222222',
  name: 'Beta Sweets',
  slug: 'beta',
  status: 'active',
};

export function membership(tenant: TenantSummary, isOwner = true): Membership {
  return {
    membership_id: `m-${tenant.slug}`,
    tenant,
    roles: [{ key: isOwner ? 'owner' : 'staff', name: isOwner ? 'Owner' : 'Staff' }],
    is_owner: isOwner,
  };
}

export function authSession(overrides: Partial<AuthSession> = {}): AuthSession {
  return {
    access_token: 'token-1',
    token_type: 'Bearer',
    expires_at: '2026-12-05T10:15:00Z',
    session_id: 'session-1',
    user: {
      id: 'user-1',
      name: 'Ravi Sharma',
      email: 'ravi@example.com',
      phone: null,
      email_verified: true,
      is_platform_admin: false,
    },
    tenant: ACME,
    memberships: [membership(ACME)],
    ...overrides,
  };
}

export function permissions(
  keys: string[],
  isOwner = false,
  overrides: Partial<MyPermissions> = {},
): MyPermissions {
  return {
    permissions: keys,
    is_owner: isOwner,
    all_branches: true,
    branch_ids: [],
    tenant_status: 'active',
    enabled_modules: ['retail', 'bulk'],
    ...overrides,
  };
}
