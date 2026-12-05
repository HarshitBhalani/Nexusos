import { usePermission } from '@/hooks/usePermission';
import { DATA_KINDS, type DataKind } from './dataioApi';

/** The kinds the user may import, in display order. */
export function useImportableKinds(): DataKind[] {
  const products = usePermission(DATA_KINDS.products.importPermission);
  const customers = usePermission(DATA_KINDS.customers.importPermission);
  const prices = usePermission(DATA_KINDS.price_list_items.importPermission);
  return [
    ...(products ? (['products'] as const) : []),
    ...(customers ? (['customers'] as const) : []),
    ...(prices ? (['price_list_items'] as const) : []),
  ];
}
