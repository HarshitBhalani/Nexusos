import type { NavItem } from '@/constants/navigation';
import type { TableColumnPref } from '@/services/preferences/tablePreferencesApi';

export const PINNED_NAV_KEY = 'dashboard';

export interface ResolvedMenuItem {
  key: string;
  label: string;
  pinned: boolean;
  visible: boolean;
}

/** Normalizes NavItem.key (e.g. `customers-section`) to backend `^[a-z][a-z0-9_]{0,39}$`. */
export function toMenuPrefKey(navKey: string): string {
  return navKey.toLowerCase().replace(/[^a-z0-9_]/g, '_');
}

/** Applies persisted per-workspace order and visibility without dropping newly added sections. */
export function resolveMenuLayout(
  items: readonly NavItem[],
  saved: readonly TableColumnPref[],
): { items: NavItem[]; config: ResolvedMenuItem[] } {
  const byPrefKey = new Map(items.map((item) => [toMenuPrefKey(item.key), item]));
  const ordered: NavItem[] = [];
  const config: ResolvedMenuItem[] = [];
  const seen = new Set<string>();

  for (const pref of saved) {
    const prefKey = toMenuPrefKey(pref.key);
    const item = byPrefKey.get(prefKey);
    if (item === undefined || seen.has(prefKey)) {
      continue;
    }
    seen.add(prefKey);
    const pinned = item.key === PINNED_NAV_KEY;
    const visible = pinned || pref.visible;
    config.push({ key: item.key, label: item.label, pinned, visible });
    if (visible) {
      ordered.push(item);
    }
  }

  for (const item of items) {
    const prefKey = toMenuPrefKey(item.key);
    if (seen.has(prefKey)) {
      continue;
    }
    const pinned = item.key === PINNED_NAV_KEY;
    config.push({ key: item.key, label: item.label, pinned, visible: true });
    ordered.push(item);
  }

  return { items: ordered, config };
}

export function toMenuPreferences(config: readonly ResolvedMenuItem[]): TableColumnPref[] {
  return config.map((item) => ({
    key: toMenuPrefKey(item.key),
    visible: item.pinned ? true : item.visible,
    width: null,
  }));
}
