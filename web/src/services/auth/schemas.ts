import { z } from 'zod';

/** Response schemas from server/api/openapi.yaml (v0.2.0). */

export const tenantStatusSchema = z.enum(['onboarding', 'active', 'suspended', 'closed']);

export const tenantSummarySchema = z.object({
  id: z.string(),
  name: z.string(),
  slug: z.string(),
  status: tenantStatusSchema,
});
export type TenantSummary = z.infer<typeof tenantSummarySchema>;

export const userSchema = z.object({
  id: z.string(),
  name: z.string(),
  email: z.string(),
  phone: z.string().nullable(),
  email_verified: z.boolean(),
  is_platform_admin: z.boolean().optional().default(false),
});
export type User = z.infer<typeof userSchema>;

export const membershipSchema = z.object({
  membership_id: z.string(),
  tenant: tenantSummarySchema,
  roles: z.array(z.object({ key: z.string(), name: z.string() })),
  is_owner: z.boolean(),
});
export type Membership = z.infer<typeof membershipSchema>;

export const authSessionSchema = z.object({
  access_token: z.string().min(1),
  token_type: z.literal('Bearer'),
  expires_at: z.string(),
  session_id: z.string(),
  user: userSchema,
  tenant: tenantSummarySchema.nullable(),
  memberships: z.array(membershipSchema),
});
export type AuthSession = z.infer<typeof authSessionSchema>;

export const registrationSchema = z.object({
  registration_id: z.string(),
  email: z.string(),
  resend_available_at: z.string(),
  code_expires_at: z.string(),
});
export type Registration = z.infer<typeof registrationSchema>;

export const themeSchema = z.enum(['light', 'dark', 'system']);

export const preferencesSchema = z.object({
  theme: themeSchema,
  language: z.string(),
});
export type Preferences = z.infer<typeof preferencesSchema>;

export const myPermissionsSchema = z.object({
  permissions: z.array(z.string()),
  is_owner: z.boolean(),
  all_branches: z.boolean(),
  branch_ids: z.array(z.string()),
  /** Read here (not from the session) so a launch shows up without signing in again. */
  tenant_status: tenantStatusSchema,
  /** Workspaces besides management; everyone needs this, not only settings viewers. */
  enabled_modules: z.array(z.string()),
});
export type MyPermissions = z.infer<typeof myPermissionsSchema>;

/** A branch the user may work in (GET /me/branches). */
export const myBranchSchema = z.object({
  id: z.string(),
  name: z.string(),
  code: z.string(),
  is_default: z.boolean(),
  /** False for branches listed only as a transfer destination (all=true). */
  accessible: z.boolean(),
});
export type MyBranch = z.infer<typeof myBranchSchema>;

export const sessionSchema = z.object({
  id: z.string(),
  user_agent: z.string().nullable(),
  ip: z.string().nullable(),
  created_at: z.string(),
  last_seen_at: z.string(),
  current: z.boolean(),
});
export type Session = z.infer<typeof sessionSchema>;

/** POST /invitations/preview: what the invite page shows before accepting. */
export const invitationPreviewSchema = z.object({
  business: z.string(),
  invited_by: z.string(),
  email_hint: z.string(),
  roles: z.array(z.string()),
  expires_at: z.string(),
  account_exists: z.boolean(),
});
export type InvitationPreview = z.infer<typeof invitationPreviewSchema>;
