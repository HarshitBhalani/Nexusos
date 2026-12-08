import { z } from 'zod';
import { apiGet, apiSend, apiSendNoContent } from '@/services/api';

/** Schemas and calls for /onboarding (server/api/openapi.yaml, Phase 4). */

export const STEP_KEYS = [
  'business_profile',
  'entities_tax',
  'branches',
  'modules',
  'products',
  'customers',
  'team',
  'preferences',
] as const;
export type StepKey = (typeof STEP_KEYS)[number];

export function isStepKey(value: string | null | undefined): value is StepKey {
  return value !== null && value !== undefined && (STEP_KEYS as readonly string[]).includes(value);
}

/** Where the wizard can be: a step, or the final review. */
export type WizardPosition = StepKey | 'review';

export const stepStatusSchema = z.enum(['pending', 'completed', 'skipped', 'action_required']);
export type StepStatus = z.infer<typeof stepStatusSchema>;

export const onboardingStepSchema = z.object({
  key: z.string(),
  required: z.boolean(),
  status: stepStatusSchema,
  problem: z.string().nullable(),
  draft: z.record(z.string(), z.unknown()),
  completed_at: z.string().nullable(),
});
export type OnboardingStep = z.infer<typeof onboardingStepSchema>;

export const onboardingStateSchema = z.object({
  status: z.enum(['not_started', 'in_progress', 'action_required', 'completed']),
  tenant_status: z.string(),
  current_step: z.string().nullable(),
  started_at: z.string().nullable(),
  completed_at: z.string().nullable(),
  steps: z.array(onboardingStepSchema),
});
export type OnboardingState = z.infer<typeof onboardingStateSchema>;

export const checklistSchema = z.object({
  dismissed: z.boolean(),
  items: z.array(
    z.object({ key: z.string(), title: z.string(), done: z.boolean(), path: z.string() }),
  ),
});
export type Checklist = z.infer<typeof checklistSchema>;

const step = (key: StepKey) => `/api/v1/onboarding/steps/${encodeURIComponent(key)}`;

export const onboardingApi = {
  state: (): Promise<OnboardingState> => apiGet('/api/v1/onboarding', onboardingStateSchema),
  saveDraft: (key: StepKey, data: Record<string, unknown>): Promise<OnboardingStep> =>
    apiSend('PUT', `${step(key)}/draft`, { data }, onboardingStepSchema),
  complete: (key: StepKey): Promise<OnboardingState> =>
    apiSend('POST', `${step(key)}/complete`, undefined, onboardingStateSchema),
  skip: (key: StepKey): Promise<OnboardingState> =>
    apiSend('POST', `${step(key)}/skip`, undefined, onboardingStateSchema),
  launch: (): Promise<OnboardingState> =>
    apiSend('POST', '/api/v1/onboarding/complete', undefined, onboardingStateSchema),
  checklist: (): Promise<Checklist> => apiGet('/api/v1/onboarding/checklist', checklistSchema),
  dismissChecklist: (): Promise<void> =>
    apiSendNoContent('POST', '/api/v1/onboarding/checklist/dismiss'),
};

export const onboardingKeys = {
  state: ['onboarding', 'state'] as const,
  checklist: ['onboarding', 'checklist'] as const,
};
