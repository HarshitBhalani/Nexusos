import { useQuery } from '@tanstack/react-query';
import { useMemo } from 'react';
import { catalogApi, catalogKeys } from './catalogApi';
import { categoryTree, flattenTree } from '../model/categories';

const LOOKUP_STALE_MS = 60_000;

/** Live categories, brands, units and tax classes for selects and filters. */
export function useCatalogLookups() {
  const categories = useQuery({
    queryKey: catalogKeys.categories(),
    queryFn: () => catalogApi.categories(),
    staleTime: LOOKUP_STALE_MS,
  });
  const brands = useQuery({
    queryKey: catalogKeys.brands(),
    queryFn: () => catalogApi.brands(),
    staleTime: LOOKUP_STALE_MS,
  });
  const units = useQuery({
    queryKey: catalogKeys.units(),
    queryFn: () => catalogApi.units(),
    staleTime: LOOKUP_STALE_MS,
  });
  const taxClasses = useQuery({
    queryKey: catalogKeys.taxClasses(),
    queryFn: () => catalogApi.taxClasses(),
    staleTime: LOOKUP_STALE_MS,
  });

  const categoryOptions = useMemo(
    () =>
      flattenTree(categoryTree(categories.data ?? [])).map((node) => ({
        value: node.category.id,
        label: node.path,
      })),
    [categories.data],
  );
  const brandOptions = useMemo(
    () => (brands.data ?? []).map((b) => ({ value: b.id, label: b.name })),
    [brands.data],
  );
  const unitOptions = useMemo(
    () => (units.data ?? []).map((u) => ({ value: u.id, label: `${u.code} — ${u.name}` })),
    [units.data],
  );
  const taxClassOptions = useMemo(
    () =>
      (taxClasses.data ?? []).map((t) => ({
        value: t.id,
        label: t.current_rate === null ? t.name : `${t.name} (${t.current_rate.rate}% GST)`,
      })),
    [taxClasses.data],
  );

  return {
    categories,
    brands,
    units,
    taxClasses,
    categoryOptions,
    brandOptions,
    unitOptions,
    taxClassOptions,
    loading: categories.isPending || brands.isPending || units.isPending || taxClasses.isPending,
  };
}
