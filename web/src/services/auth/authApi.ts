import { z } from 'zod';
import { apiGet, apiSend, apiSendNoContent, type ApiRequestConfig } from '@/services/api';
import {
  authSessionSchema,
  myPermissionsSchema,
  preferencesSchema,
  registrationSchema,
  sessionSchema,
  type AuthSession,
  type MyPermissions,
  type Preferences,
  type Registration,
  type Session,
} from './schemas';

const AUTH = '/api/v1/auth';

/** Public auth calls: no bearer token, and a 401 here never triggers refresh/sign-out. */
const PUBLIC: ApiRequestConfig = { nxPublic: true };

/** Endpoints that read the refresh cookie require this CSRF header. */
const COOKIE_CALL: ApiRequestConfig = {
  nxPublic: true,
  headers: { 'X-Requested-With': 'nexusos' },
};

export interface RegisterInput {
  owner_name: string;
  email: string;
  phone?: string | undefined;
  password: string;
  business_name: string;
  country?: string | undefined;
  state?: string | undefined;
  city?: string | undefined;
  accept_terms: true;
}

export const authApi = {
  login: (email: string, password: string): Promise<AuthSession> =>
    apiSend('POST', `${AUTH}/login`, { email, password }, authSessionSchema, PUBLIC),

  register: (input: RegisterInput, idempotencyKey: string): Promise<Registration> =>
    apiSend('POST', `${AUTH}/register`, input, registrationSchema, {
      ...PUBLIC,
      headers: { 'Idempotency-Key': idempotencyKey },
    }),

  resendRegistration: (registrationId: string): Promise<Registration> =>
    apiSend(
      'POST',
      `${AUTH}/register/resend`,
      { registration_id: registrationId },
      registrationSchema,
      PUBLIC,
    ),

  verifyRegistration: (registrationId: string, code: string): Promise<AuthSession> =>
    apiSend(
      'POST',
      `${AUTH}/register/verify`,
      { registration_id: registrationId, code },
      authSessionSchema,
      PUBLIC,
    ),

  refresh: (): Promise<AuthSession> =>
    apiSend('POST', `${AUTH}/refresh`, undefined, authSessionSchema, COOKIE_CALL),

  logout: (): Promise<void> => apiSendNoContent('POST', `${AUTH}/logout`, undefined, COOKIE_CALL),

  /** Authenticated (bearer) call: may itself go through refresh-and-retry. */
  switchTenant: (tenantId: string): Promise<AuthSession> =>
    apiSend('POST', `${AUTH}/switch-tenant`, { tenant_id: tenantId }, authSessionSchema),

  forgotPassword: (email: string): Promise<void> =>
    apiSendNoContent('POST', `${AUTH}/password/forgot`, { email }, PUBLIC),

  resetPassword: (email: string, code: string, newPassword: string): Promise<void> =>
    apiSendNoContent(
      'POST',
      `${AUTH}/password/reset`,
      { email, code, new_password: newPassword },
      PUBLIC,
    ),
};

export const meApi = {
  permissions: (): Promise<MyPermissions> => apiGet('/api/v1/me/permissions', myPermissionsSchema),
  preferences: (): Promise<Preferences> => apiGet('/api/v1/me/preferences', preferencesSchema),
  updatePreferences: (update: Partial<Preferences>): Promise<Preferences> =>
    apiSend('PUT', '/api/v1/me/preferences', update, preferencesSchema),
  sessions: (): Promise<Session[]> => apiGet('/api/v1/me/sessions', z.array(sessionSchema)),
  revokeSession: (id: string): Promise<void> =>
    apiSendNoContent('DELETE', `/api/v1/me/sessions/${encodeURIComponent(id)}`),
  changePassword: (currentPassword: string, newPassword: string): Promise<void> =>
    apiSendNoContent('PUT', '/api/v1/me/password', {
      current_password: currentPassword,
      new_password: newPassword,
    }),
};
