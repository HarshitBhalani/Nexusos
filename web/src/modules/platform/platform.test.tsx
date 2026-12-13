import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { ok, type MockApi, type MockReply } from '@/services/api/testing/mockAdapter';
import { resetAuthStore } from '@/stores/authStore';
import { resetSupportStore } from '@/stores/supportStore';
import { mockAppApi } from '@/test/appApi';
import { ACME, authSession, permissions } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';
import type { PlatformTenantSummary, SupportGrant } from './api/platformApi';

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
  resetSupportStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
  resetSupportStore();
});

const PAGE_META = { page: 1, page_size: 25, total: 1, total_pages: 1 };

function okPage(data: unknown): MockReply {
  return { status: 200, body: { success: true, data, meta: PAGE_META } };
}

const SAMPLE_TENANT: PlatformTenantSummary = {
  id: ACME.id,
  name: ACME.name,
  slug: ACME.slug,
  status: 'active',
  plan_code: 'standard',
  country: 'IN',
  currency: 'INR',
  state: 'Maharashtra',
  city: 'Mumbai',
  owner_user_id: 'user-1',
  owner_name: 'Ravi Sharma',
  owner_email: 'ravi@example.com',
  branch_count: 2,
  active_member_count: 5,
  onboarding_started_at: '2026-12-01T10:00:00Z',
  onboarding_completed_at: '2026-12-02T10:00:00Z',
  completed_steps: 4,
  skipped_steps: 0,
  total_steps: 8,
  suspended_at: null,
  suspended_reason: null,
  version: 1,
  created_at: '2026-12-01T10:00:00Z',
  updated_at: '2026-12-02T10:00:00Z',
};

const SAMPLE_GRANT: SupportGrant = {
  id: 'grant-1',
  tenant_id: ACME.id,
  tenant_name: ACME.name,
  tenant_slug: ACME.slug,
  platform_user_id: 'admin-1',
  platform_user_name: 'Platform Op',
  platform_user_email: 'ops@nexusos.in',
  reason: 'Investigate GST invoice rounding query',
  scope: 'read',
  duration_hours: 4,
  status: 'approved',
  effective_status: 'approved',
  requested_at: '2026-12-13T09:00:00Z',
  approved_by: 'user-1',
  approved_by_name: 'Ravi Sharma',
  approved_at: '2026-12-13T09:05:00Z',
  expires_at: '2099-12-13T13:05:00Z',
  revoked_by: null,
  revoked_by_name: null,
  revoked_at: null,
  decision_note: 'Approved',
  version: 2,
};

function adminSession() {
  const base = authSession();
  return authSession({
    user: {
      ...base.user,
      id: 'admin-1',
      name: 'Platform Op',
      email: 'ops@nexusos.in',
      is_platform_admin: true,
    },
    tenant: null,
    memberships: [],
  });
}

describe('Phase 10B audit logs, support access, and platform console', () => {
  it('renders tenant audit logs and inspects before/after JSON diff', async () => {
    api = mockAppApi({
      session: authSession(),
      permissions: permissions(['audit.log.view'], false),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/audit-logs') {
          return okPage([
            {
              id: 'audit-1',
              tenant_id: ACME.id,
              actor_type: 'platform_support',
              actor_id: 'admin-1',
              actor_name: 'Platform Op',
              actor_email: 'ops@nexusos.in',
              action: 'customer.updated',
              entity_type: 'customer',
              entity_id: 'cust-1',
              before: { credit_limit: '10000' },
              after: { credit_limit: '25000' },
              reason: 'Limit review',
              request_id: 'req-42',
              ip: '127.0.0.1',
              occurred_at: '2026-12-13T10:00:00Z',
            },
          ]);
        }
        return undefined;
      },
    });

    const user = userEvent.setup();
    renderApp('/t/acme/management/settings/audit-logs');

    expect(await screen.findByText('customer.updated', {}, FIND_OPTS)).toBeVisible();
    expect(screen.getByText('platform_support')).toBeVisible();
    await user.click(screen.getByRole('button', { name: /Inspect$/ }));

    expect(await screen.findByText(/"credit_limit": "25000"/)).toBeVisible();
  });

  it('lets tenant admins approve pending support requests and revoke active grants', async () => {
    let currentGrant: SupportGrant = {
      ...SAMPLE_GRANT,
      status: 'requested',
      effective_status: 'requested',
      expires_at: null,
      approved_by: null,
      approved_by_name: null,
      approved_at: null,
      version: 1,
    };

    api = mockAppApi({
      session: authSession(),
      permissions: permissions(['tenant.settings.view', 'tenant.settings.manage'], false),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/support-access') {
          return okPage([currentGrant]);
        }
        if (req.method === 'POST' && req.path === '/api/v1/support-access/grant-1/approve') {
          currentGrant = { ...SAMPLE_GRANT };
          return ok(currentGrant);
        }
        if (req.method === 'POST' && req.path === '/api/v1/support-access/grant-1/revoke') {
          currentGrant = { ...SAMPLE_GRANT, status: 'revoked', effective_status: 'revoked' };
          return ok(currentGrant);
        }
        return undefined;
      },
    });

    const user = userEvent.setup();
    renderApp('/t/acme/management/settings/support-access');

    await user.click(await screen.findByRole('button', { name: /Approve$/ }, FIND_OPTS));
    const approveDialog = await screen.findByRole('dialog');
    await user.click(within(approveDialog).getByRole('button', { name: 'Approve grant' }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/support-access/grant-1/approve')).toHaveLength(1);
    });

    await user.click(await screen.findByRole('button', { name: /Revoke$/ }, FIND_OPTS));
    const revokeDialog = await screen.findByRole('dialog');
    await user.click(within(revokeDialog).getByRole('button', { name: 'Revoke immediately' }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/support-access/grant-1/revoke')).toHaveLength(1);
    });
  });

  it('blocks non-platform-admins from /platform/* with 403', async () => {
    api = mockAppApi({ session: authSession() });
    renderApp('/platform/tenants');

    expect(await screen.findByText("You don't have access to this", {}, FIND_OPTS)).toBeVisible();
  });

  it('supports platform directory, suspend, onboarding, health, and audited X-Support-Grant-ID support mode', async () => {
    let tenant: PlatformTenantSummary = { ...SAMPLE_TENANT };
    api = mockAppApi({
      session: adminSession(),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/platform/tenants') {
          return okPage([tenant]);
        }
        if (req.method === 'GET' && req.path === `/api/v1/platform/tenants/${ACME.id}`) {
          return ok({
            ...tenant,
            onboarding_steps: [{ step_key: 'business_profile', status: 'completed' }],
            recent_platform_audit: [],
          });
        }
        if (req.method === 'POST' && req.path === `/api/v1/platform/tenants/${ACME.id}/suspend`) {
          tenant = {
            ...tenant,
            status: 'suspended',
            suspended_reason: 'Billing review',
            version: 2,
          };
          return ok({ ...tenant, onboarding_steps: [], recent_platform_audit: [] });
        }
        if (req.method === 'GET' && req.path === '/api/v1/platform/onboarding') {
          return okPage({
            summary: { total_tenants: 4, in_onboarding: 2, completed: 2, stalled_over_24h: 1 },
            items: [{ ...tenant, status: 'onboarding' }],
          });
        }
        if (req.method === 'GET' && req.path === '/api/v1/platform/support-access') {
          return okPage([SAMPLE_GRANT]);
        }
        if (req.method === 'GET' && req.path === '/api/v1/platform/health') {
          return ok({
            status: 'healthy',
            checked_at: '2026-12-13T10:00:00Z',
            uptime_seconds: 1200,
            database: { status: 'ok', latency_ms: 2, details: { schema_version: 27 } },
            redis: { status: 'ok', latency_ms: 1, details: { db_size: 4 } },
            queues: [
              {
                queue: 'default',
                pending: 0,
                active: 0,
                scheduled: 1,
                retry: 0,
                archived: 0,
                paused: false,
              },
            ],
            runtime: { goroutines: 18, heap_alloc_bytes: 12_582_912, go_version: 'go1.25' },
          });
        }
        return undefined;
      },
    });

    const user = userEvent.setup();
    const router = renderApp('/platform/tenants');

    expect(await screen.findByText(ACME.name, {}, FIND_OPTS)).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Manage' }));

    await user.click(await screen.findByRole('button', { name: /Suspend tenant$/ }, FIND_OPTS));
    const susDialog = await screen.findByRole('dialog');
    await user.type(within(susDialog).getByPlaceholderText(/Explain why/), 'Billing review hold');
    await user.click(within(susDialog).getByRole('button', { name: 'Suspend tenant' }));

    await waitFor(() => {
      expect(api?.callsTo('POST', `/api/v1/platform/tenants/${ACME.id}/suspend`)).toHaveLength(1);
    });

    await user.click(screen.getByText('Onboarding'));
    expect(await screen.findByText('Stalled > 24h', {}, FIND_OPTS)).toBeVisible();

    await user.click(screen.getByText('System health'));
    expect(await screen.findByText('PostgreSQL', {}, FIND_OPTS)).toBeVisible();
    expect(screen.getByText('go1.25')).toBeVisible();

    await user.click(screen.getByText('Support access'));
    await user.click(await screen.findByRole('button', { name: /Enter support mode$/ }, FIND_OPTS));

    expect(
      await screen.findByText(/Support mode \(Read-only\) — Acme Traders/, {}, FIND_OPTS),
    ).toBeVisible();
    await waitFor(() => {
      const permCalls = api?.callsTo('GET', '/api/v1/me/permissions') ?? [];
      expect(permCalls.some((c) => c.headers.get('X-Support-Grant-ID') === 'grant-1')).toBe(true);
    });

    await user.click(screen.getByRole('button', { name: 'Exit support mode' }));
    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/platform/support-access');
    });
  });
});
