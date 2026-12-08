import { z } from 'zod';
import { apiGet, apiSend, apiSendNoContent } from '@/services/api';
import { roleSchema, type Role } from '@/services/tenant/tenantApi';

/** Schemas and calls for /team, role management and invitations (Phase 4). */

const roleRefSchema = z.object({ id: z.string(), key: z.string(), name: z.string() });
export type RoleRef = z.infer<typeof roleRefSchema>;

export const memberStatusSchema = z.enum(['active', 'suspended', 'removed']);
export type MemberStatus = z.infer<typeof memberStatusSchema>;

export const memberSchema = z.object({
  membership_id: z.string(),
  user: z.object({ id: z.string(), name: z.string(), email: z.string() }),
  status: memberStatusSchema,
  is_owner: z.boolean(),
  is_account_owner: z.boolean(),
  is_you: z.boolean(),
  roles: z.array(roleRefSchema),
  all_branches: z.boolean(),
  branch_ids: z.array(z.string()),
  joined_at: z.string(),
  last_active_at: z.string().nullable(),
  version: z.number().int(),
});
export type Member = z.infer<typeof memberSchema>;

export const invitationStatusSchema = z.enum(['pending', 'accepted', 'revoked', 'expired']);
export type InvitationStatus = z.infer<typeof invitationStatusSchema>;

export const invitationSchema = z.object({
  id: z.string(),
  email: z.string(),
  status: invitationStatusSchema,
  roles: z.array(roleRefSchema),
  all_branches: z.boolean(),
  branch_ids: z.array(z.string()),
  expires_at: z.string(),
  invited_by: z.object({ id: z.string(), name: z.string() }),
  send_count: z.number().int(),
  last_sent_at: z.string(),
  accepted_at: z.string().nullable(),
  created_at: z.string(),
});
export type Invitation = z.infer<typeof invitationSchema>;

/** Access given to a member or invitee. */
export interface AccessInput {
  role_ids: string[];
  all_branches: boolean;
  branch_ids: string[];
}

export interface RoleInput {
  name?: string | undefined;
  description?: string | undefined;
  permissions?: string[] | undefined;
}

const id = (value: string) => encodeURIComponent(value);

export const teamApi = {
  members: (status?: MemberStatus): Promise<Member[]> =>
    apiGet('/api/v1/team/members', z.array(memberSchema), { params: { status } }),
  updateMemberAccess: (
    membershipId: string,
    input: AccessInput & { version: number },
  ): Promise<Member> =>
    apiSend('PATCH', `/api/v1/team/members/${id(membershipId)}`, input, memberSchema),
  suspend: (membershipId: string): Promise<Member> =>
    apiSend('POST', `/api/v1/team/members/${id(membershipId)}/suspend`, undefined, memberSchema),
  activate: (membershipId: string): Promise<Member> =>
    apiSend('POST', `/api/v1/team/members/${id(membershipId)}/activate`, undefined, memberSchema),
  remove: (membershipId: string): Promise<void> =>
    apiSendNoContent('POST', `/api/v1/team/members/${id(membershipId)}/remove`),

  invitations: (status?: InvitationStatus): Promise<Invitation[]> =>
    apiGet('/api/v1/team/invitations', z.array(invitationSchema), { params: { status } }),
  invite: (input: AccessInput & { email: string }): Promise<Invitation> =>
    apiSend('POST', '/api/v1/team/invitations', input, invitationSchema),
  resend: (invitationId: string): Promise<Invitation> =>
    apiSend(
      'POST',
      `/api/v1/team/invitations/${id(invitationId)}/resend`,
      undefined,
      invitationSchema,
    ),
  revoke: (invitationId: string): Promise<Invitation> =>
    apiSend(
      'POST',
      `/api/v1/team/invitations/${id(invitationId)}/revoke`,
      undefined,
      invitationSchema,
    ),

  createRole: (input: RoleInput): Promise<Role> =>
    apiSend('POST', '/api/v1/roles', input, roleSchema),
  updateRole: (roleId: string, input: RoleInput & { version: number }): Promise<Role> =>
    apiSend('PATCH', `/api/v1/roles/${id(roleId)}`, input, roleSchema),
  deleteRole: (roleId: string): Promise<void> =>
    apiSendNoContent('DELETE', `/api/v1/roles/${id(roleId)}`),
};

export const teamKeys = {
  all: ['team'] as const,
  members: (status?: MemberStatus) => ['team', 'members', status ?? 'current'] as const,
  invitations: (status?: InvitationStatus) => ['team', 'invitations', status ?? 'all'] as const,
};
