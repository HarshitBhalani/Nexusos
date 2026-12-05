import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '@/services/api';
import { ACME, BETA, authSession, membership } from '@/test/fixtures';
import { homePathFor, loginPathWithNext, refreshWithRaceRetry, safeNextPath } from './session';

describe('safeNextPath', () => {
  it('accepts same-origin paths with query and hash', () => {
    expect(safeNextPath('/t/acme/management/dashboard')).toBe('/t/acme/management/dashboard');
    expect(safeNextPath('/t/acme/retail/dashboard?tab=1#top')).toBe(
      '/t/acme/retail/dashboard?tab=1#top',
    );
  });

  it.each([
    ['protocol-relative URL', '//evil.com'],
    ['protocol-relative URL with path', '//evil.com/t/acme'],
    ['absolute http URL', 'https://evil.com/'],
    ['absolute URL to this origin', `${window.location.origin}/t/acme`],
    ['javascript URL', 'javascript:alert(1)'],
    ['backslash trick', '/\\evil.com'],
    ['relative path', 't/acme'],
    ['control character', '/\t/evil.com'],
    ['login loop', '/login?next=/x'],
    ['empty', ''],
  ])('rejects %s', (_label, next) => {
    expect(safeNextPath(next)).toBeNull();
  });

  it('rejects missing values', () => {
    expect(safeNextPath(null)).toBeNull();
    expect(safeNextPath(undefined)).toBeNull();
  });
});

describe('loginPathWithNext', () => {
  it('encodes the return path', () => {
    expect(loginPathWithNext('/t/acme/management/settings/sessions')).toBe(
      '/login?next=%2Ft%2Facme%2Fmanagement%2Fsettings%2Fsessions',
    );
  });

  it('drops unsafe or trivial paths', () => {
    expect(loginPathWithNext('/')).toBe('/login');
    expect(loginPathWithNext('//evil.com')).toBe('/login');
  });
});

describe('homePathFor', () => {
  it('prefers the active tenant, then the first membership', () => {
    expect(homePathFor({ tenant: BETA, memberships: [membership(ACME)] })).toBe(
      '/t/beta/management/dashboard',
    );
    expect(homePathFor({ tenant: null, memberships: [membership(ACME)] })).toBe(
      '/t/acme/management/dashboard',
    );
    expect(homePathFor({ tenant: null, memberships: [] })).toBe('/');
  });
});

describe('refreshWithRaceRetry', () => {
  const noWait = () => Promise.resolve();
  const httpError = (status: number, code: string) =>
    new ApiError({ kind: 'http', status, code, message: code });

  it('retries once after 409 REFRESH_RACE', async () => {
    const session = authSession();
    const refresh = vi
      .fn<() => Promise<typeof session>>()
      .mockRejectedValueOnce(httpError(409, 'REFRESH_RACE'))
      .mockResolvedValueOnce(session);
    await expect(refreshWithRaceRetry(refresh, noWait)).resolves.toBe(session);
    expect(refresh).toHaveBeenCalledTimes(2);
  });

  it('does not retry other errors', async () => {
    const refresh = vi.fn(() => Promise.reject(httpError(401, 'SESSION_REVOKED')));
    await expect(refreshWithRaceRetry(refresh, noWait)).rejects.toMatchObject({
      code: 'SESSION_REVOKED',
    });
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it('gives up after one retry', async () => {
    const refresh = vi.fn(() => Promise.reject(httpError(409, 'REFRESH_RACE')));
    await expect(refreshWithRaceRetry(refresh, noWait)).rejects.toMatchObject({
      code: 'REFRESH_RACE',
    });
    expect(refresh).toHaveBeenCalledTimes(2);
  });
});
