import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { fail, ok, type MockApi } from '@/services/api/testing/mockAdapter';
import { resetAuthStore, useAuthStore } from '@/stores/authStore';
import { mockAppApi } from '@/test/appApi';
import { authSession } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';
import { saveRegistration } from '../registrationStorage';

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

const REGISTRATION = {
  registration_id: '33333333-3333-4333-8333-333333333333',
  email: 'ravi@example.com',
  resend_available_at: '2000-01-01T00:00:00Z',
  code_expires_at: '2999-01-01T00:00:00Z',
};

describe('RegisterPage', () => {
  it('maps details.fields from VALIDATION_FAILED onto the form and reuses the Idempotency-Key', async () => {
    const user = userEvent.setup();
    api = mockAppApi({
      session: null,
      handle: (request) =>
        request.path === '/api/v1/auth/register'
          ? fail(422, 'VALIDATION_FAILED', {
              fields: {
                email: 'An account with this email already exists.',
                password: 'Password is too common.',
              },
            })
          : undefined,
    });
    renderApp('/register');

    await user.type(await screen.findByLabelText('Your name', {}, FIND_OPTS), 'Ravi Sharma');
    await user.type(screen.getByLabelText('Email'), 'ravi@example.com');
    await user.type(screen.getByLabelText('Password'), 'Kite-Lantern-Moss-42');
    await user.type(screen.getByLabelText('Business name'), 'Shree Sweets');
    await user.click(screen.getByRole('checkbox'));
    await user.click(screen.getByRole('button', { name: 'Create account' }));

    expect(
      await screen.findByText('An account with this email already exists.', {}, FIND_OPTS),
    ).toBeInTheDocument();
    expect(screen.getByText('Password is too common.')).toBeInTheDocument();

    const first = api.callsTo('POST', '/api/v1/auth/register')[0];
    expect(first?.body).toMatchObject({
      owner_name: 'Ravi Sharma',
      email: 'ravi@example.com',
      business_name: 'Shree Sweets',
      country: 'IN',
      accept_terms: true,
    });
    const key = first?.headers.get('Idempotency-Key');
    expect(typeof key).toBe('string');

    // Re-submitting the same details is a retry of the same submission: same key.
    await user.click(screen.getByRole('button', { name: 'Create account' }));
    await screen.findByText('An account with this email already exists.', {}, FIND_OPTS);
    const calls = api.callsTo('POST', '/api/v1/auth/register');
    expect(calls).toHaveLength(2);
    expect(calls[1]?.headers.get('Idempotency-Key')).toBe(key);
  });

  it('validates on the client with the contract rules before calling the API', async () => {
    const user = userEvent.setup();
    api = mockAppApi({ session: null });
    renderApp('/register');

    await user.type(await screen.findByLabelText('Password', {}, FIND_OPTS), 'short');
    await user.click(screen.getByRole('button', { name: 'Create account' }));

    expect(
      await screen.findByText('Use at least 10 characters.', {}, FIND_OPTS),
    ).toBeInTheDocument();
    expect(await screen.findByText('You must accept the terms to continue.')).toBeInTheDocument();
    expect(api.callsTo('POST', '/api/v1/auth/register')).toHaveLength(0);
  });
});

describe('VerifyRegistrationPage', () => {
  it('shows attempts_remaining from an OTP_INVALID error', async () => {
    const user = userEvent.setup();
    saveRegistration(REGISTRATION);
    api = mockAppApi({
      session: null,
      handle: (request) =>
        request.path === '/api/v1/auth/register/verify'
          ? fail(422, 'OTP_INVALID', { attempts_remaining: 2 })
          : undefined,
    });
    renderApp('/register/verify');

    await user.type(await screen.findByLabelText('Verification code', {}, FIND_OPTS), '123456');
    await user.click(screen.getByRole('button', { name: 'Verify and continue' }));

    expect(
      await screen.findByText('That code is not correct. 2 attempts left.', {}, FIND_OPTS),
    ).toBeInTheDocument();
    expect(api.callsTo('POST', '/api/v1/auth/register/verify')[0]?.body).toEqual({
      registration_id: REGISTRATION.registration_id,
      code: '123456',
    });
  });

  it('signs in and lands on the new tenant after a correct code', async () => {
    const user = userEvent.setup();
    saveRegistration(REGISTRATION);
    api = mockAppApi({
      session: null,
      handle: (request) =>
        request.path === '/api/v1/auth/register/verify' ? ok(authSession(), 201) : undefined,
    });
    const router = renderApp('/register/verify');

    await user.type(await screen.findByLabelText('Verification code', {}, FIND_OPTS), '123456');
    await user.click(screen.getByRole('button', { name: 'Verify and continue' }));

    expect(
      await screen.findByRole('heading', { name: 'Management workspace' }, FIND_OPTS),
    ).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/t/acme/management/dashboard');
    expect(useAuthStore.getState().accessToken).toBe('token-1');
  });
});

describe('LoginPage', () => {
  it('signs in and goes to a safe next path', async () => {
    const user = userEvent.setup();
    api = mockAppApi({
      session: null,
      handle: (request) => (request.path === '/api/v1/auth/login' ? ok(authSession()) : undefined),
    });
    const router = renderApp('/login?next=%2Ft%2Facme%2Fretail%2Fdashboard');

    await user.type(await screen.findByLabelText('Email', {}, FIND_OPTS), 'ravi@example.com');
    await user.type(screen.getByLabelText('Password'), 'Kite-Lantern-Moss-42');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));

    expect(
      await screen.findByRole('heading', { name: 'Retail workspace' }, FIND_OPTS),
    ).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/t/acme/retail/dashboard');
  });

  it('ignores an unsafe next and shows the lockout wait from Retry-After', async () => {
    const user = userEvent.setup();
    let attempts = 0;
    api = mockAppApi({
      session: null,
      handle: (request) => {
        if (request.path !== '/api/v1/auth/login') {
          return undefined;
        }
        attempts += 1;
        return attempts === 1
          ? fail(429, 'ACCOUNT_LOCKED', undefined, { 'Retry-After': '120' })
          : ok(authSession());
      },
    });
    const router = renderApp('/login?next=%2F%2Fevil.com');

    await user.type(await screen.findByLabelText('Email', {}, FIND_OPTS), 'ravi@example.com');
    await user.type(screen.getByLabelText('Password'), 'Kite-Lantern-Moss-42');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    expect(await screen.findByText(/Try again in 2 minutes\./, {}, FIND_OPTS)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    expect(
      await screen.findByRole('heading', { name: 'Management workspace' }, FIND_OPTS),
    ).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/t/acme/management/dashboard');
  });
});
