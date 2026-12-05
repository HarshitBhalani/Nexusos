import { useMutation, useQueryClient } from '@tanstack/react-query';
import { authApi } from '@/services/auth/authApi';
import { useAuthStore } from '@/stores/authStore';

/**
 * POST /auth/switch-tenant, then store the new session and drop every cached query:
 * data from one tenant must never be shown under another.
 */
export function useSwitchTenant() {
  const queryClient = useQueryClient();
  const setSession = useAuthStore((state) => state.setSession);
  return useMutation({
    mutationFn: (tenantId: string) => authApi.switchTenant(tenantId),
    onSuccess: (session) => {
      queryClient.clear();
      setSession(session);
    },
  });
}
