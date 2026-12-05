import { describe, expect, it } from 'vitest';
import { THEME_STORAGE_KEY, resolveTheme, useThemeStore } from './themeStore';

describe('resolveTheme', () => {
  it('follows the system setting when the preference is "system"', () => {
    expect(resolveTheme('system', true)).toBe('dark');
    expect(resolveTheme('system', false)).toBe('light');
  });

  it('ignores the system setting for explicit preferences', () => {
    expect(resolveTheme('light', true)).toBe('light');
    expect(resolveTheme('dark', false)).toBe('dark');
  });
});

describe('useThemeStore', () => {
  it('persists the preference in the shape the pre-paint script reads', () => {
    useThemeStore.getState().setPreference('dark');

    const raw = localStorage.getItem(THEME_STORAGE_KEY);
    expect(raw).not.toBeNull();
    const stored = JSON.parse(raw ?? '{}') as { state?: { preference?: string } };
    expect(stored.state?.preference).toBe('dark');
  });
});
