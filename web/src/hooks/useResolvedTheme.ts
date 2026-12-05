import { useSyncExternalStore } from 'react';
import { resolveTheme, useThemeStore, type ResolvedTheme } from '@/stores/themeStore';

const DARK_QUERY = '(prefers-color-scheme: dark)';

function subscribe(onChange: () => void): () => void {
  const mql = window.matchMedia(DARK_QUERY);
  mql.addEventListener('change', onChange);
  return () => {
    mql.removeEventListener('change', onChange);
  };
}

function systemPrefersDark(): boolean {
  return window.matchMedia(DARK_QUERY).matches;
}

/** The theme actually applied, following the OS setting when the preference is "system". */
export function useResolvedTheme(): ResolvedTheme {
  const preference = useThemeStore((state) => state.preference);
  const prefersDark = useSyncExternalStore(subscribe, systemPrefersDark, () => false);
  return resolveTheme(preference, prefersDark);
}
