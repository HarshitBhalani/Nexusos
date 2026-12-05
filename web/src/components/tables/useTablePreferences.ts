import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  tablePreferencesApi,
  tablePreferencesQueryKey,
  type TablePreferences,
  type TablePreferencesInput,
} from '@/services/preferences/tablePreferencesApi';
import { useAuthStore } from '@/stores/authStore';

/**
 * The signed-in user's layout and saved views for one table. Saving updates the cache at once
 * (the table re-renders immediately) and rolls back if the server refuses.
 */
export function useTablePreferences(tableKey: string) {
  const tenantId = useAuthStore((state) => state.tenant?.id);
  const queryClient = useQueryClient();
  const queryKey = tablePreferencesQueryKey(tenantId, tableKey);

  const query = useQuery({
    queryKey,
    queryFn: () => tablePreferencesApi.get(tableKey),
    enabled: tenantId !== undefined,
    staleTime: Infinity,
  });

  const save = useMutation({
    mutationFn: (input: TablePreferencesInput) => tablePreferencesApi.save(tableKey, input),
    onMutate: async (input) => {
      await queryClient.cancelQueries({ queryKey });
      const previous = queryClient.getQueryData<TablePreferences>(queryKey);
      queryClient.setQueryData<TablePreferences>(queryKey, {
        table_key: tableKey,
        updated_at: previous?.updated_at ?? null,
        ...input,
      });
      return { previous };
    },
    onError: (_error, _input, context) => {
      queryClient.setQueryData(queryKey, context?.previous);
    },
    onSuccess: (saved) => {
      queryClient.setQueryData(queryKey, saved);
    },
  });

  const current: TablePreferencesInput = {
    columns: query.data?.columns ?? [],
    saved_views: query.data?.saved_views ?? [],
  };
  return { preferences: current, loaded: query.isSuccess, save };
}
