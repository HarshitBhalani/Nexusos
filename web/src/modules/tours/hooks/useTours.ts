import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useAuthStore } from '@/stores/authStore';
import { toursApi, toursQueryKey, type TourState, type TourStatus } from '../api/toursApi';
import type { TourKey } from '../model/tours';

/** Tours the user has finished or dismissed in the active business. */
export function useTours() {
  const tenantId = useAuthStore((state) => state.tenant?.id);
  return useQuery({
    queryKey: toursQueryKey(tenantId),
    queryFn: toursApi.list,
    enabled: tenantId !== undefined,
    staleTime: Infinity,
  });
}

/** Records how a tour ended. Best effort: a failure only means the tour may be offered again. */
export function useSaveTour() {
  const tenantId = useAuthStore((state) => state.tenant?.id);
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ key, status }: { key: TourKey; status: TourStatus }) =>
      toursApi.save(key, status),
    onSuccess: (saved) => {
      queryClient.setQueryData<TourState[]>(toursQueryKey(tenantId), (current = []) => [
        ...current.filter((tour) => tour.key !== saved.key),
        saved,
      ]);
    },
  });
}
