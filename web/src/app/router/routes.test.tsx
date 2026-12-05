import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fail, ok, type MockApi } from '@/services/api/testing/mockAdapter';
import { resetAuthStore } from '@/stores/authStore';
import { mockAppApi } from '@/test/appApi';
import { ACME, BETA, authSession, membership, permissions } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';

// Keep route tests independent of a running API.
vi.mock('@/modules/system/api/systemApi', () => ({
  useSystemInfo: () => ({
    isPending: false,
    isError: false,
    isSuccess: true,
    data: {
      name: 'nexusos-api',
      version: 'test',
      environment: 'test',
      time: '2026-12-04T10:00:00Z',
    },
    refetch: vi.fn(),
  }),
  useProbe: () => ({
    isPending: true,
    isError: false,
    isSuccess: false,
    isFetching: false,
    refetch: vi.fn(),
  }),
}));

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

describe('app routes (signed in)', () => {
  it('redirects / to the management dashboard of the active tenant', async () => {
    api = mockAppApi({ session: authSession() });
    const router = renderApp('/');

    expect(
      await screen.findByRole('heading', { name: 'Management workspace' }, FIND_OPTS),
    ).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/t/acme/management/dashboard');
    expect(api.callsTo('POST', '/api/v1/auth/refresh')).toHaveLength(1);
  });

  it('renders the workspace from the URL', async () => {
    api = mockAppApi({ session: authSession() });
    renderApp('/t/acme/retail/dashboard');

    expect(
      await screen.findByRole('heading', { name: 'Retail workspace' }, FIND_OPTS),
    ).toBeInTheDocument();
  });

  it('shows a 404 page for an unknown workspace', async () => {
    api = mockAppApi({ session: authSession() });
    renderApp('/t/acme/unknown/dashboard');

    expect(await screen.findByText('Page not found', {}, FIND_OPTS)).toBeInTheDocument();
  });

  it('serves standalone error pages by status code', async () => {
    api = mockAppApi({ session: null });
    renderApp('/error/503?request_id=req-9');

    expect(
      await screen.findByText('Service temporarily unavailable', {}, FIND_OPTS),
    ).toBeInTheDocument();
    expect(screen.getByText('req-9')).toBeInTheDocument();
  });
});

describe('guards', () => {
  it('RequireAuth sends signed-out users to /login with the page as next', async () => {
    api = mockAppApi({ session: null });
    const router = renderApp('/t/acme/management/settings/sessions');

    expect(await screen.findByRole('heading', { name: 'Sign in' }, FIND_OPTS)).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/login');
    expect(new URLSearchParams(router.state.location.search).get('next')).toBe(
      '/t/acme/management/settings/sessions',
    );
  });

  it('signs out and redirects to login when the API reports SESSION_REVOKED', async () => {
    api = mockAppApi({
      session: authSession(),
      handle: (request) =>
        request.path === '/api/v1/me/sessions' ? fail(401, 'SESSION_REVOKED') : undefined,
    });
    const router = renderApp('/t/acme/management/settings/sessions');

    expect(await screen.findByRole('heading', { name: 'Sign in' }, FIND_OPTS)).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/login');
    expect(new URLSearchParams(router.state.location.search).get('next')).toBe(
      '/t/acme/management/settings/sessions',
    );
  });

  it('explains when the user has no organisation, offering only sign-out', async () => {
    api = mockAppApi({ session: authSession({ tenant: null, memberships: [] }) });
    renderApp('/');

    expect(
      await screen.findByText("You're not part of an organisation yet", {}, FIND_OPTS),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Sign out' })).toBeInTheDocument();
  });

  it('calls switch-tenant when the URL names another of the user’s tenants', async () => {
    const memberships = [membership(ACME), membership(BETA)];
    api = mockAppApi({
      session: authSession({ memberships }),
      handle: (request) =>
        request.path === '/api/v1/auth/switch-tenant'
          ? ok(authSession({ access_token: 'token-beta', tenant: BETA, memberships }))
          : undefined,
    });
    const router = renderApp('/t/beta/management/dashboard');

    expect(
      await screen.findByRole('heading', { name: 'Management workspace' }, FIND_OPTS),
    ).toBeInTheDocument();
    const switches = api.callsTo('POST', '/api/v1/auth/switch-tenant');
    expect(switches).toHaveLength(1);
    expect(switches[0]?.body).toEqual({ tenant_id: BETA.id });
    expect(router.state.location.pathname).toBe('/t/beta/management/dashboard');
    // Permissions are loaded with the new tenant's token.
    const permissionCalls = api.callsTo('GET', '/api/v1/me/permissions');
    expect(permissionCalls.at(-1)?.headers.get('Authorization')).toBe('Bearer token-beta');
  });

  it('shows 404 for a tenant slug that is not one of the user’s memberships', async () => {
    api = mockAppApi({ session: authSession() });
    renderApp('/t/someone-else/management/dashboard');

    expect(await screen.findByText('Page not found', {}, FIND_OPTS)).toBeInTheDocument();
    expect(api.callsTo('POST', '/api/v1/auth/switch-tenant')).toHaveLength(0);
  });
});

describe('permission-gated navigation', () => {
  it('hides sidebar items whose permission the user lacks', async () => {
    api = mockAppApi({
      session: authSession(),
      permissions: permissions(['org.entity.view']),
    });
    renderApp('/t/acme/management/dashboard');

    // jsdom has no wide viewport, so the shell is in mobile mode: open the navigation drawer.
    await userEvent.click(
      await screen.findByRole('button', { name: 'Open navigation' }, FIND_OPTS),
    );

    const nav = (
      await screen.findAllByRole('navigation', { name: 'Main navigation' }, FIND_OPTS)
    )[0];
    if (nav === undefined) {
      throw new Error('navigation not rendered');
    }
    await waitFor(() => {
      expect(within(nav).getByText('Business entities')).toBeInTheDocument();
    });
    expect(within(nav).getByText('Sessions')).toBeInTheDocument();
    expect(within(nav).queryByText('Branches')).not.toBeInTheDocument();
    expect(within(nav).queryByText('Roles')).not.toBeInTheDocument();
  });

  it('shows the 403 state on a gated page reached by URL', async () => {
    api = mockAppApi({ session: authSession(), permissions: permissions([]) });
    renderApp('/t/acme/management/settings/branches');

    expect(
      await screen.findByText("You don't have access to this", {}, FIND_OPTS),
    ).toBeInTheDocument();
    expect(api.callsTo('GET', '/api/v1/branches')).toHaveLength(0);
  });
});
