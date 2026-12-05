import type { Category } from '../api/catalogApi';

export interface CategoryNode {
  category: Category;
  path: string;
  depth: number;
  children: CategoryNode[];
}

/** Server order (sort_order, then name) is kept within each level. */
export function categoryTree(categories: readonly Category[]): CategoryNode[] {
  const byParent = new Map<string | null, Category[]>();
  const ids = new Set(categories.map((c) => c.id));
  for (const category of categories) {
    // An orphan (parent filtered out, e.g. archived) is shown at the top level.
    const parent =
      category.parent_id !== null && ids.has(category.parent_id) ? category.parent_id : null;
    byParent.set(parent, [...(byParent.get(parent) ?? []), category]);
  }
  const build = (parent: string | null, prefix: string, depth: number): CategoryNode[] =>
    (byParent.get(parent) ?? []).map((category) => {
      const path = prefix === '' ? category.name : `${prefix} › ${category.name}`;
      return { category, path, depth, children: build(category.id, path, depth + 1) };
    });
  return build(null, '', 0);
}

/** Depth-first list of nodes, for selects. */
export function flattenTree(nodes: readonly CategoryNode[]): CategoryNode[] {
  return nodes.flatMap((node) => [node, ...flattenTree(node.children)]);
}

/** Ids of a category and everything below it (a category can't move under these). */
export function subtreeIds(nodes: readonly CategoryNode[], id: string): Set<string> {
  const found = flattenTree(nodes).find((node) => node.category.id === id);
  return new Set(found === undefined ? [] : flattenTree([found]).map((n) => n.category.id));
}
