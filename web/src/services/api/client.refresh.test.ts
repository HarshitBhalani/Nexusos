import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { z } from 'zod';
import { installAuthBridge, REFRESH_LOCK_NAME } from '@/services/auth/session';
import { resetAuthStore, useAuthStore } from '@/stores/authStore';
import { authSession } from '@/test/fixtures';
import { apiGet, apiSend } from './client';
import { ApiError } from './errors';
import { fail, mockApi, ok, type MockApi } from './testing/mockAdapter';

const okSchema = z.object({ ok: z.boolean() });
let api: MockApi | undefined;

beforeEach(() => {
  installAuthBridge();
  resetAuthStore();
  useAuthStore.getState().setSession(authSession({ access_token: 'old-token' }));
});

afterEach(() => {
  api?.restore();
  api = undefined;
  Reflect.deleteProperty(navigator, 'locks');
});

/** Resource endpoints reject the old token with `code`; the refresh endpoint issues `new-token`. */
function expiringTokenApi(code = 'TOKEN_EXPIRED') {
  return mockApi(async (request) => {
    if (request.path === '/api/v1/auth/refresh') {
      // Slow enough that both 401s arrive while the refresh is still in flight.
      await new Promise((resolve) => setTimeout(resolve, 20));
      return ok(authSession({ access_token: 'new-token' }));
    }
    return request.headers.get('Authorization') === 'Bearer new-token'
      ? ok({ ok: true })
      : fail(401, code);
  });
}

describe('API client refresh handling', () => {
  it('refreshes once for concurrent 401 TOKEN_EXPIRED responses and retries both requests', async () => {
    api = expiringTokenApi();

    const [first, second] = await Promise.all([
      apiGet('/api/v1/first', okSchema),
      apiSend('POST', '/api/v1/second', { name: 'x' }, okSchema),
    ]);

    expect(first).toEqual({ ok: true });
    expect(second).toEqual({ ok: true });
    const refreshes = api.callsTo('POST', '/api/v1/auth/refresh');
    expect(refreshes).toHaveLength(1);
    expect(refreshes[0]?.headers.get('X-Requested-With')).toBe('nexusos');
    expect(refreshes[0]?.headers.has('Authorization')).toBe(false);
    for (const path of ['/api/v1/first', '/api/v1/second']) {
      const calls = api.calls.filter((call) => call.path === path);
      expect(calls.map((call) => call.headers.get('Authorization'))).toEqual([
        'Bearer old-token',
        'Bearer new-token',
      ]);
    }
    // The retried POST carries the same body.
    expect(api.callsTo('POST', '/api/v1/second')[1]?.body).toEqual({ name: 'x' });
    expect(useAuthStore.getState().accessToken).toBe('new-token');
  });

  it('treats 401 TOKEN_STALE like an expired token', async () => {
    api = expiringTokenApi('TOKEN_STALE');
    await expect(apiGet('/api/v1/first', okSchema)).resolves.toEqual({ ok: true });
    expect(api.callsTo('POST', '/api/v1/auth/refresh')).toHaveLength(1);
  });

  it('serialises the refresh across tabs with navigator.locks when available', async () => {
    const request = vi.fn((_name: string, callback: () => Promise<unknown>) => callback());
    Object.defineProperty(navigator, 'locks', { configurable: true, value: { request } });
    api = expiringTokenApi();

    await Promise.all([apiGet('/api/v1/first', okSchema), apiGet('/api/v1/second', okSchema)]);

    expect(request).toHaveBeenCalledTimes(1);
    expect(request.mock.calls[0]?.[0]).toBe(REFRESH_LOCK_NAME);
  });

  it('signs out on 401 SESSION_REVOKED without refreshing', async () => {
    api = mockApi(() => fail(401, 'SESSION_REVOKED'));

    await expect(apiGet('/api/v1/first', okSchema)).rejects.toMatchObject({
      code: 'SESSION_REVOKED',
    });
    expect(api.callsTo('POST', '/api/v1/auth/refresh')).toHaveLength(0);
    expect(useAuthStore.getState()).toMatchObject({
      status: 'signedOut',
      accessToken: null,
      signOutReason: 'session-ended',
    });
  });

  it('signs out when the refresh itself reports the session expired', async () => {
    api = mockApi((request) =>
      request.path === '/api/v1/auth/refresh'
        ? fail(401, 'SESSION_EXPIRED')
        : fail(401, 'TOKEN_EXPIRED'),
    );

    await expect(apiGet('/api/v1/first', okSchema)).rejects.toMatchObject({
      code: 'TOKEN_EXPIRED',
    });
    expect(api.callsTo('GET', '/api/v1/first')).toHaveLength(1);
    expect(useAuthStore.getState().status).toBe('signedOut');
  });

  it('keeps the session and does not retry for other errors', async () => {
    api = mockApi(() => fail(403, 'FORBIDDEN'));

    const error = await apiSend('POST', '/api/v1/first', {}, okSchema).catch(
      (caught: unknown) => caught,
    );
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 403, code: 'FORBIDDEN' });
    expect(api.calls).toHaveLength(1);
    expect(useAuthStore.getState().status).toBe('authenticated');
  });

  it('reads Retry-After into the error', async () => {
    api = mockApi(() => fail(429, 'RATE_LIMITED', undefined, { 'Retry-After': '90' }));
    await expect(apiGet('/api/v1/first', okSchema)).rejects.toMatchObject({
      code: 'RATE_LIMITED',
      retryAfterSeconds: 90,
    });
  });
});
