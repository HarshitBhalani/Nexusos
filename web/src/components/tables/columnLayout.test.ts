import { describe, expect, it } from 'vitest';
import { moveColumn, resolveLayout, setColumnVisible, type ColumnDef } from './columnLayout';

const defs: ColumnDef[] = [
  { key: 'name', hideable: false },
  { key: 'sku' },
  { key: 'brand', defaultHidden: true },
  { key: 'price' },
];

const keys = (layout: { key: string; visible: boolean }[]) =>
  layout.map((item) => `${item.key}${item.visible ? '' : '(hidden)'}`).join(' ');

describe('resolveLayout', () => {
  it('uses the definition without preferences', () => {
    expect(keys(resolveLayout(defs, []))).toBe('name sku brand(hidden) price');
  });

  it('applies saved order and visibility, but never hides a fixed column', () => {
    const layout = resolveLayout(defs, [
      { key: 'price', visible: true, width: 120 },
      { key: 'name', visible: false, width: null },
      { key: 'brand', visible: true, width: null },
      { key: 'sku', visible: false, width: null },
    ]);
    expect(keys(layout)).toBe('price name brand sku(hidden)');
    expect(layout[0]?.width).toBe(120);
  });

  it('slots new columns after their predecessor and drops removed ones', () => {
    const layout = resolveLayout(defs, [
      { key: 'price', visible: true, width: null },
      { key: 'gone', visible: true, width: null },
      { key: 'name', visible: true, width: null },
    ]);
    expect(keys(layout)).toBe('price name sku brand(hidden)');
  });
});

describe('editing the layout', () => {
  it('moves within bounds and toggles visibility', () => {
    const layout = resolveLayout(defs, []);
    expect(keys(moveColumn(layout, 'sku', -1))).toBe('sku name brand(hidden) price');
    expect(keys(moveColumn(layout, 'name', -1))).toBe('name sku brand(hidden) price');
    expect(keys(moveColumn(layout, 'price', 1))).toBe('name sku brand(hidden) price');
    expect(keys(setColumnVisible(layout, 'brand', true))).toBe('name sku brand price');
  });
});
