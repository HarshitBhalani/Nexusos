import { useQuery } from '@tanstack/react-query';
import { useEffect } from 'react';
import { preferencesQueryKey } from '@/hooks/useThemePreference';
import { meApi } from '@/services/auth/authApi';
import { useAuthStore } from '@/stores/authStore';
import { useThemeStore } from '@/stores/themeStore';

/**
 * After sign-in, the server's preferences become the source of truth for the theme.
 * localStorage stays as the pre-paint cache so the first frame is already in the right theme.
 */
export function PreferencesSync() {
  const userId = useAuthStore((state) => state.user?.id);
  const setPreference = useThemeStore((state) => state.setPreference);
  const { data } = useQuery({
    queryKey: preferencesQueryKey(userId),
    queryFn: meApi.preferences,
    enabled: userId !== undefined,
    staleTime: Infinity,
  });

  useEffect(() => {
    if (data !== undefined) {
      setPreference(data.theme);
    }
  }, [data, setPreference]);

  return null;
}
