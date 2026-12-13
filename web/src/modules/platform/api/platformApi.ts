import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { z } from 'zod';
import { apiGet, apiGetPage, apiGetWithMeta, apiSend, type Page } from '@/services/api';
import { useAuthStore } from '@/stores/authStore';

export const actorTypeSchema = z.enum(['user', 'platform_admin', 'platform_support', 'system']);
export type AuditActorType = z.infer<typeof actorTypeSchema>;

export const ACTOR_TYPE_COLOR: Readonly<Record<AuditActorType, string>> = {
  user: 'default',
  platform_admin: 'purple',
  platform_support: 'gold',
  system: 'blue',
};

export const TENANT_STATUS_COLORS: Readonly<
  Record<'onboarding' | 'active' | 'suspended' | 'closed', string>
> = {
  onboarding: 'blue',
  active: 'green',
  suspended: 'red',
  closed: 'default',
};

export const auditLogEntrySchema = z.object({
  id: z.string(),
  tenant_id: z.string().nullable().optional(),
  actor_type: actorTypeSchema,
  actor_id: z.string().nullable().optional(),
  actor_name: z.string().nullable().optional(),
  actor_email: z.string().nullable().optional(),
  action: z.string(),
  entity_type: z.string(),
  entity_id: z.string().nullable().optional(),
  before: z.unknown().optional(),
  after: z.unknown().optional(),
  reason: z.string().nullable().optional(),
  request_id: z.string().nullable().optional(),
  ip: z.string().nullable().optional(),
  user_agent: z.string().nullable().optional(),
  occurred_at: z.string(),
});
export type AuditLogEntry = z.infer<typeof auditLogEntrySchema>;

export const platformTenantSummarySchema = z.object({
  id: z.string(),
  name: z.string(),
  slug: z.string(),
  status: z.enum(['onboarding', 'active', 'suspended', 'closed']),
  plan_code: z.string(),
  country: z.string(),
  currency: z.string(),
  state: z.string().nullable().optional(),
  city: z.string().nullable().optional(),
  owner_user_id: z.string(),
  owner_name: z.string(),
  owner_email: z.string(),
  branch_count: z.number(),
  active_member_count: z.number(),
  onboarding_started_at: z.string().nullable().optional(),
  onboarding_completed_at: z.string().nullable().optional(),
  completed_steps: z.number(),
  skipped_steps: z.number(),
  total_steps: z.number(),
  suspended_at: z.string().nullable().optional(),
  suspended_reason: z.string().nullable().optional(),
  version: z.number().int(),
  created_at: z.string(),
  updated_at: z.string(),
});
export type PlatformTenantSummary = z.infer<typeof platformTenantSummarySchema>;

export const onboardingStepStatusSchema = z.object({
  step_key: z.string(),
  status: z.string(),
  completed_at: z.string().nullable().optional(),
});

export const platformTenantDetailSchema = platformTenantSummarySchema.extend({
  suspended_by: z.string().nullable().optional(),
  onboarding_dismissed_at: z.string().nullable().optional(),
  onboarding_steps: z.array(onboardingStepStatusSchema),
  recent_platform_audit: z.array(auditLogEntrySchema),
});
export type PlatformTenantDetail = z.infer<typeof platformTenantDetailSchema>;

export const onboardingSummarySchema = z.object({
  total_tenants: z.number(),
  in_onboarding: z.number(),
  completed: z.number(),
  stalled_over_24h: z.number(),
});

export const onboardingPipelineSchema = z.object({
  summary: onboardingSummarySchema,
  items: z.array(platformTenantSummarySchema),
});
export type OnboardingPipeline = z.infer<typeof onboardingPipelineSchema>;

export const supportGrantSchema = z.object({
  id: z.string(),
  tenant_id: z.string(),
  tenant_name: z.string(),
  tenant_slug: z.string(),
  platform_user_id: z.string(),
  platform_user_name: z.string(),
  platform_user_email: z.string(),
  reason: z.string(),
  scope: z.enum(['read', 'write']),
  duration_hours: z.number().int(),
  status: z.enum(['requested', 'approved', 'rejected', 'revoked']),
  effective_status: z.enum(['requested', 'approved', 'rejected', 'revoked', 'expired']),
  requested_at: z.string(),
  approved_by: z.string().nullable().optional(),
  approved_by_name: z.string().nullable().optional(),
  approved_at: z.string().nullable().optional(),
  expires_at: z.string().nullable().optional(),
  revoked_by: z.string().nullable().optional(),
  revoked_by_name: z.string().nullable().optional(),
  revoked_at: z.string().nullable().optional(),
  decision_note: z.string().nullable().optional(),
  version: z.number().int(),
});
export type SupportGrant = z.infer<typeof supportGrantSchema>;

export const queueStatSchema = z.object({
  queue: z.string(),
  pending: z.number(),
  active: z.number(),
  scheduled: z.number(),
  retry: z.number(),
  archived: z.number(),
  paused: z.boolean(),
});

export const healthCheckSchema = z.object({
  status: z.string(),
  latency_ms: z.number(),
  details: z.record(z.string(), z.unknown()).optional(),
});

export const platformHealthSchema = z.object({
  status: z.enum(['healthy', 'degraded']),
  checked_at: z.string(),
  uptime_seconds: z.number(),
  database: healthCheckSchema,
  redis: healthCheckSchema,
  queues: z.array(queueStatSchema).optional(),
  runtime: z.record(z.string(), z.unknown()),
});
export type PlatformHealth = z.infer<typeof platformHealthSchema>;

export const platformApi = {
  tenantAuditLogs: (params: Record<string, string>): Promise<Page<AuditLogEntry>> =>
    apiGetPage('/api/v1/audit-logs', auditLogEntrySchema, params),
  tenantSupportGrants: (params: Record<string, string>): Promise<Page<SupportGrant>> =>
    apiGetPage('/api/v1/support-access', supportGrantSchema, params),
  approveSupport: (
    id: string,
    input: { note?: string; duration_hours?: number; version?: number },
  ): Promise<SupportGrant> =>
    apiSend('POST', `/api/v1/support-access/${id}/approve`, input, supportGrantSchema),
  rejectSupport: (
    id: string,
    input: { reason?: string; version?: number },
  ): Promise<SupportGrant> =>
    apiSend('POST', `/api/v1/support-access/${id}/reject`, input, supportGrantSchema),
  revokeSupport: (
    id: string,
    input: { reason?: string; version?: number },
  ): Promise<SupportGrant> =>
    apiSend('POST', `/api/v1/support-access/${id}/revoke`, input, supportGrantSchema),

  platformTenants: (params: Record<string, string>): Promise<Page<PlatformTenantSummary>> =>
    apiGetPage('/api/v1/platform/tenants', platformTenantSummarySchema, params),
  platformTenant: (id: string): Promise<PlatformTenantDetail> =>
    apiGet(`/api/v1/platform/tenants/${id}`, platformTenantDetailSchema),
  suspendTenant: (
    id: string,
    input: { reason: string; version?: number },
  ): Promise<PlatformTenantDetail> =>
    apiSend('POST', `/api/v1/platform/tenants/${id}/suspend`, input, platformTenantDetailSchema),
  resumeTenant: (
    id: string,
    input: { reason?: string; version?: number },
  ): Promise<PlatformTenantDetail> =>
    apiSend('POST', `/api/v1/platform/tenants/${id}/resume`, input, platformTenantDetailSchema),
  platformOnboarding: (params: Record<string, string>) =>
    apiGetWithMeta('/api/v1/platform/onboarding', onboardingPipelineSchema, params),
  platformSupportGrants: (params: Record<string, string>): Promise<Page<SupportGrant>> =>
    apiGetPage('/api/v1/platform/support-access', supportGrantSchema, params),
  requestSupportAccess: (input: {
    tenant_id: string;
    reason: string;
    scope: 'read' | 'write';
    duration_hours: number;
  }): Promise<SupportGrant> =>
    apiSend('POST', '/api/v1/platform/support-access', input, supportGrantSchema),
  platformAuditLogs: (params: Record<string, string>): Promise<Page<AuditLogEntry>> =>
    apiGetPage('/api/v1/platform/audit-logs', auditLogEntrySchema, params),
  platformTenantAuditLogs: (
    tenantId: string,
    params: Record<string, string>,
  ): Promise<Page<AuditLogEntry>> =>
    apiGetPage(`/api/v1/platform/tenants/${tenantId}/audit-logs`, auditLogEntrySchema, params),
  platformHealth: (): Promise<PlatformHealth> =>
    apiGet('/api/v1/platform/health', platformHealthSchema),
};

export function useTenantAuditLogs(params: Record<string, string>) {
  const tenantId = useAuthStore((s) => s.tenant?.id);
  return useQuery({
    queryKey: ['audit-logs', tenantId ?? 'none', params],
    queryFn: () => platformApi.tenantAuditLogs(params),
  });
}

export function useTenantSupportGrants(params: Record<string, string>) {
  const tenantId = useAuthStore((s) => s.tenant?.id);
  return useQuery({
    queryKey: ['support-access', 'tenant', tenantId ?? 'none', params],
    queryFn: () => platformApi.tenantSupportGrants(params),
  });
}

export function useDecideSupportGrant() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      action,
      id,
      note,
      duration_hours,
      version,
    }: {
      action: 'approve' | 'reject' | 'revoke';
      id: string;
      note?: string;
      duration_hours?: number;
      version?: number;
    }) => {
      if (action === 'approve') {
        return platformApi.approveSupport(id, { note, duration_hours, version });
      }
      if (action === 'reject') {
        return platformApi.rejectSupport(id, { reason: note, version });
      }
      return platformApi.revokeSupport(id, { reason: note, version });
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['support-access'] });
    },
  });
}

export function usePlatformTenants(params: Record<string, string>) {
  return useQuery({
    queryKey: ['platform', 'tenants', params],
    queryFn: () => platformApi.platformTenants(params),
  });
}

export function usePlatformTenant(id: string | undefined) {
  return useQuery({
    queryKey: ['platform', 'tenant', id],
    queryFn: () => platformApi.platformTenant(id ?? ''),
    enabled: id !== undefined,
  });
}

export function useSuspendResumeTenant(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      action,
      reason,
      version,
    }: {
      action: 'suspend' | 'resume';
      reason: string;
      version?: number;
    }) =>
      action === 'suspend'
        ? platformApi.suspendTenant(id, { reason, version })
        : platformApi.resumeTenant(id, { reason, version }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['platform', 'tenants'] });
      void qc.invalidateQueries({ queryKey: ['platform', 'tenant', id] });
      void qc.invalidateQueries({ queryKey: ['platform', 'onboarding'] });
      void qc.invalidateQueries({ queryKey: ['platform', 'audit-logs'] });
    },
  });
}

export function usePlatformOnboarding(params: Record<string, string>) {
  return useQuery({
    queryKey: ['platform', 'onboarding', params],
    queryFn: () => platformApi.platformOnboarding(params),
  });
}

export function usePlatformSupportGrants(params: Record<string, string>) {
  return useQuery({
    queryKey: ['platform', 'support-access', params],
    queryFn: () => platformApi.platformSupportGrants(params),
  });
}

export function useRequestSupportAccess() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: platformApi.requestSupportAccess,
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['platform', 'support-access'] });
      void qc.invalidateQueries({ queryKey: ['platform', 'audit-logs'] });
    },
  });
}

export function usePlatformAuditLogs(params: Record<string, string>) {
  return useQuery({
    queryKey: ['platform', 'audit-logs', params],
    queryFn: () => platformApi.platformAuditLogs(params),
  });
}

export function usePlatformTenantAuditLogs(
  tenantId: string | undefined,
  params: Record<string, string>,
  enabled = true,
) {
  return useQuery({
    queryKey: ['platform', 'tenant-audit', tenantId, params],
    queryFn: () => platformApi.platformTenantAuditLogs(tenantId ?? '', params),
    enabled: enabled && tenantId !== undefined,
    retry: false,
  });
}

export function usePlatformHealth() {
  return useQuery({
    queryKey: ['platform', 'health'],
    queryFn: platformApi.platformHealth,
  });
}
