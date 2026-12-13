import { useCallback, useMemo } from 'react';
import type { NavItem } from '@/constants/navigation';
import type { Workspace } from '@/constants/workspaces';
import { useTablePreferences } from '@/components/tables/useTablePreferences';
import { resolveMenuLayout, toMenuPreferences, type ResolvedMenuItem } from './menuPreferences';

export function menuTableKey(workspace: Workspace): string {
  return `menu.${workspace}`;
}

/** Per-user, per-workspace sidebar ordering and visibility backed by GET|PUT /me/tables/menu.{workspace}. */
export function useMenuPreferences(workspace: Workspace, visibleItems: readonly NavItem[]) {
  const { preferences, loaded, save } = useTablePreferences(menuTableKey(workspace));

  const resolved = useMemo(
    () => resolveMenuLayout(visibleItems, preferences.columns),
    [visibleItems, preferences.columns],
  );

  const saveLayout = useCallback(
    (next: readonly ResolvedMenuItem[]) => {
      save.mutate({
        columns: toMenuPreferences(next),
        saved_views: [],
      });
    },
    [save],
  );

  const resetLayout = useCallback(() => {
    save.mutate({ columns: [], saved_views: [] });
  }, [save]);

  return {
    items: resolved.items,
    config: resolved.config,
    isCustomized: preferences.columns.length > 0,
    loaded,
    saving: save.isPending,
    saveLayout,
    resetLayout,
  };
}
