import type { AuthSession, MyPermissions } from '@/services/auth/schemas';
import {
  fail,
  mockApi,
  ok,
  type MockApi,
  type MockReply,
  type MockRequest,
} from '@/services/api/testing/mockAdapter';
import { permissions as permissionSet } from './fixtures';

export interface AppApiOptions {
  /** Session returned by POST /auth/refresh on load; null means signed out (401). */
  session: AuthSession | null;
  permissions?: MyPermissions;
  /** Handles anything else first; return undefined to fall through to the defaults. */
  handle?: (request: MockRequest) => MockReply | Promise<MockReply> | undefined;
}

/** Mock API for full-app tests: session restore, permissions, preferences, plus overrides. */
export function mockAppApi({ session, permissions, handle }: AppApiOptions): MockApi {
  return mockApi(async (request) => {
    const custom = await handle?.(request);
    if (custom !== undefined) {
      return custom;
    }
    switch (`${request.method} ${request.path}`) {
      case 'POST /api/v1/auth/refresh':
        return session === null ? fail(401, 'SESSION_EXPIRED') : ok(session);
      case 'GET /api/v1/me/permissions':
        return ok(permissions ?? permissionSet([], true));
      case 'GET /api/v1/me/preferences':
        return ok({ theme: 'system', language: 'en' });
      default:
        return fail(404, 'RESOURCE_NOT_FOUND');
    }
  });
}
