import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { fail, noContent, ok, type MockApi } from '@/services/api/testing/mockAdapter';
import { resetAuthStore } from '@/stores/authStore';
import { mockAppApi } from '@/test/appApi';
import { authSession } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';

const PREVIEW = {
  business: 'Acme Traders',
  invited_by: 'Ravi Sharma',
  email_hint: 's***@example.com',
  roles: ['Cashier'],
  expires_at: '2026-12-12T10:00:00Z',
  account_exists: false,
};

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

describe('invitation page', () => {
  it('creates an account from the invitation and opens the business', async () => {
    api = mockAppApi({
      session: null,
      handle: (request) => {
        switch (`${request.method} ${request.path}`) {
          case 'POST /api/v1/invitations/preview':
            return ok(PREVIEW);
          case 'POST /api/v1/invitations/accept':
            return ok(authSession(), 201);
          default:
            return undefined;
        }
      },
    });
    const user = userEvent.setup();
    const router = renderApp('/invite/tok-123');

    expect(
      await screen.findByRole('heading', { name: 'Join Acme Traders' }, FIND_OPTS),
    ).toBeVisible();
    expect(screen.getByText('s***@example.com')).toBeInTheDocument();
    await user.type(screen.getByLabelText('Your name'), 'Sita Rao');
    await user.type(screen.getByLabelText('Password'), 'Saffron-Ledger-42');
    await user.click(screen.getByRole('button', { name: 'Accept and create account' }));

    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/t/acme/management/dashboard');
    });
    expect(api.callsTo('POST', '/api/v1/invitations/preview')[0]?.body).toEqual({
      token: 'tok-123',
    });
    expect(api.callsTo('POST', '/api/v1/invitations/accept')[0]?.body).toEqual({
      token: 'tok-123',
      name: 'Sita Rao',
      password: 'Saffron-Ledger-42',
    });
  });

  it('asks an existing user to sign in, then returns to the invitation', async () => {
    api = mockAppApi({
      session: null,
      handle: (request) =>
        request.path === '/api/v1/invitations/preview'
          ? ok({ ...PREVIEW, account_exists: true })
          : undefined,
    });
    const user = userEvent.setup();
    const router = renderApp('/invite/tok-123');

    await user.click(await screen.findByRole('button', { name: 'Sign in to accept' }, FIND_OPTS));
    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/login');
    });
    expect(router.state.location.search).toBe(`?next=${encodeURIComponent('/invite/tok-123')}`);
  });

  it('tells a signed-in user on another account to switch accounts', async () => {
    api = mockAppApi({
      session: authSession(),
      handle: (request) => {
        switch (`${request.method} ${request.path}`) {
          case 'POST /api/v1/invitations/preview':
            return ok({ ...PREVIEW, account_exists: true });
          case 'POST /api/v1/invitations/join':
            return fail(403, 'INVITATION_EMAIL_MISMATCH');
          case 'POST /api/v1/auth/logout':
            return noContent();
          default:
            return undefined;
        }
      },
    });
    const user = userEvent.setup();
    renderApp('/invite/tok-123');

    await user.click(await screen.findByRole('button', { name: 'Join Acme Traders' }, FIND_OPTS));
    expect(
      await screen.findByText(/You're signed in as ravi@example.com, but this invitation is for/),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Sign out' }));

    // Signed out on the same page: the invitation is loaded again and offers sign-in.
    expect(
      await screen.findByRole('button', { name: 'Sign in to accept' }, FIND_OPTS),
    ).toBeVisible();
    expect(api.callsTo('POST', '/api/v1/invitations/preview').length).toBeGreaterThanOrEqual(1);
  });

  it('explains an invitation that can no longer be used', async () => {
    api = mockAppApi({
      session: null,
      handle: (request) =>
        request.path === '/api/v1/invitations/preview'
          ? fail(404, 'INVITATION_INVALID')
          : undefined,
    });
    renderApp('/invite/expired');
    expect(
      await screen.findByText("This invitation can't be used", {}, FIND_OPTS),
    ).toBeInTheDocument();
  });
});
