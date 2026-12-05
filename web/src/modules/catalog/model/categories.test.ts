import { describe, expect, it } from 'vitest';
import type { Category } from '../api/catalogApi';
import { categoryTree, flattenTree, subtreeIds } from './categories';

const cat = (id: string, name: string, parent: string | null = null): Category => ({
  id,
  name,
  parent_id: parent,
  sort_order: 0,
  archived_at: null,
  version: 1,
});

const categories = [
  cat('a', 'Sweets'),
  cat('b', 'Dry fruit'),
  cat('a1', 'Bengali', 'a'),
  cat('a1x', 'Rasgulla', 'a1'),
  cat('o', 'Orphan', 'missing'),
];

describe('category tree', () => {
  it('builds paths in server order and lifts orphans to the top', () => {
    const flat = flattenTree(categoryTree(categories));
    expect(flat.map((n) => `${String(n.depth)}:${n.path}`)).toEqual([
      '0:Sweets',
      '1:Sweets › Bengali',
      '2:Sweets › Bengali › Rasgulla',
      '0:Dry fruit',
      '0:Orphan',
    ]);
  });

  it('finds a subtree', () => {
    expect([...subtreeIds(categoryTree(categories), 'a')].sort()).toEqual(['a', 'a1', 'a1x']);
    expect(subtreeIds(categoryTree(categories), 'zzz').size).toBe(0);
  });
});
