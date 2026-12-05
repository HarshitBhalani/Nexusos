import { useMutation, useQueryClient } from '@tanstack/react-query';
import { meApi } from '@/services/auth/authApi';
import { useAuthStore } from '@/stores/authStore';
import { useThemeStore, type ThemePreference } from '@/stores/themeStore';

export const preferencesQueryKey = (userId: string | undefined) =>
  ['me', 'preferences', userId ?? 'none'] as const;

/** Saves the theme to /me/preferences when signed in; always updates the local cache. */
export function useSaveThemePreference(): (theme: ThemePreference) => void {
  const queryClient = useQueryClient();
  const setPreference = useThemeStore((state) => state.setPreference);
  const userId = useAuthStore((state) =>
    state.status === 'authenticated' ? state.user?.id : undefined,
  );
  const save = useMutation({
    mutationFn: (theme: ThemePreference) => meApi.updatePreferences({ theme }),
    onSuccess: (preferences) => {
      queryClient.setQueryData(preferencesQueryKey(userId), preferences);
    },
  });
  return (theme) => {
    setPreference(theme);
    if (userId !== undefined) {
      save.mutate(theme);
    }
  };
}
