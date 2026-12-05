import type { TableColumnPref } from '@/services/preferences/tablePreferencesApi';

/** What the layout needs to know about a column. */
export interface ColumnDef {
  key: string;
  /** Columns that identify the row (e.g. Name) can't be hidden. Default true. */
  hideable?: boolean;
  defaultHidden?: boolean;
}

export interface ColumnLayoutItem {
  key: string;
  visible: boolean;
  width: number | null;
}

/**
 * Merges saved preferences with the table's columns. Saved order and visibility win; columns
 * the preferences don't mention (added in a later release) keep their default visibility and
 * slot in after the column that precedes them in the table definition. Saved keys that no
 * longer exist are dropped.
 */
export function resolveLayout(
  defs: readonly ColumnDef[],
  prefs: readonly TableColumnPref[],
): ColumnLayoutItem[] {
  const byKey = new Map(defs.map((def) => [def.key, def]));
  const layout: ColumnLayoutItem[] = [];
  for (const pref of prefs) {
    const def = byKey.get(pref.key);
    if (def !== undefined && !layout.some((item) => item.key === pref.key)) {
      layout.push({
        key: pref.key,
        visible: def.hideable === false ? true : pref.visible,
        width: pref.width,
      });
    }
  }
  defs.forEach((def, index) => {
    if (layout.some((item) => item.key === def.key)) {
      return;
    }
    const item = { key: def.key, visible: def.defaultHidden !== true, width: null };
    const previous = index === 0 ? undefined : defs[index - 1]?.key;
    const at = previous === undefined ? -1 : layout.findIndex((i) => i.key === previous);
    layout.splice(at + 1, 0, item);
  });
  return layout;
}

/** Moves a column one place up (-1) or down (+1). */
export function moveColumn(
  layout: readonly ColumnLayoutItem[],
  key: string,
  delta: -1 | 1,
): ColumnLayoutItem[] {
  const from = layout.findIndex((item) => item.key === key);
  const to = from + delta;
  if (from < 0 || to < 0 || to >= layout.length) {
    return [...layout];
  }
  const next = [...layout];
  const [item] = next.splice(from, 1);
  if (item !== undefined) {
    next.splice(to, 0, item);
  }
  return next;
}

export function setColumnVisible(
  layout: readonly ColumnLayoutItem[],
  key: string,
  visible: boolean,
): ColumnLayoutItem[] {
  return layout.map((item) => (item.key === key ? { ...item, visible } : item));
}
