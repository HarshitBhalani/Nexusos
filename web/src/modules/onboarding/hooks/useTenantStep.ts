import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { FormInstance } from 'antd';
import { applyServerFieldErrors } from '@/components/forms/formErrors';
import { permissionsQueryKey } from '@/hooks/usePermission';
import { toApiError } from '@/services/api';
import {
  tenantApi,
  tenantQueryKey,
  type TenantDetail,
  type TenantPatch,
} from '@/services/tenant/tenantApi';
import { useAuthStore } from '@/stores/authStore';
import { onboardingApi, type StepKey } from '../api/onboardingApi';
import { useDraftAutosave } from './useDraftAutosave';
import { useStep, useWizard } from './useWizard';

/**
 * A step that edits the business profile or settings (PATCH /tenant) and is then completed.
 * Draft values autosave and win over saved values when the step is reopened.
 */
export function useTenantStep<V extends object>(
  key: StepKey,
  form: FormInstance<V>,
  fields: readonly string[],
  toPatch: (values: V, tenant: TenantDetail) => Omit<TenantPatch, 'version'>,
) {
  const { advance } = useWizard();
  const step = useStep(key);
  const queryClient = useQueryClient();
  const tenantId = useAuthStore((state) => state.tenant?.id);
  const tenant = useQuery({ queryKey: tenantQueryKey, queryFn: tenantApi.tenant });
  const draft = useDraftAutosave(key);

  const save = useMutation({
    mutationFn: async (values: V) => {
      if (tenant.data === undefined) {
        throw new Error('The business profile has not loaded yet.');
      }
      draft.cancel();
      const updated = await tenantApi.updateTenant({
        ...toPatch(values, tenant.data),
        version: tenant.data.version,
      });
      queryClient.setQueryData(tenantQueryKey, updated);
      return onboardingApi.complete(key);
    },
    onSuccess: async (state) => {
      // Enabled workspaces are read from /me/permissions.
      await queryClient.invalidateQueries({ queryKey: permissionsQueryKey(tenantId) });
      advance(state, key);
    },
    onError: async (error) => {
      if (toApiError(error).code === 'VERSION_CONFLICT') {
        await queryClient.invalidateQueries({ queryKey: tenantQueryKey });
        return;
      }
      applyServerFieldErrors(form, error, [...fields]);
    },
  });

  return {
    tenant,
    draft: (step?.draft ?? {}) as Partial<V>,
    draftStatus: draft.status,
    onValuesChange: (_changed: unknown, all: V) => {
      draft.schedule(all as Record<string, unknown>);
    },
    save,
  };
}
