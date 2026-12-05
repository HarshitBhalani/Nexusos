import { z } from 'zod';
import type { ProductFields as ProductFieldsInput, RecordStatusValue } from '../api/catalogApi';

export const productRules = {
  name: z
    .string({ error: 'Enter a product name.' })
    .trim()
    .min(1, 'Enter a product name.')
    .max(200, 'Use at most 200 characters.'),
  description: z.string().max(4000, 'Use at most 4000 characters.').optional(),
  unit_id: z.string({ error: 'Choose a unit.' }).min(1, 'Choose a unit.'),
};

export interface ProductFormValues {
  name: string;
  description?: string;
  category_id?: string;
  brand_id?: string;
  unit_id: string;
  tax_class_id?: string;
  track_stock: boolean;
  status: RecordStatusValue;
  has_variants: boolean;
}

export const PRODUCT_FIELD_NAMES = [
  'name',
  'description',
  'category_id',
  'brand_id',
  'unit_id',
  'tax_class_id',
  'track_stock',
  'status',
  'has_variants',
] as const;

export function toProductFields(values: ProductFormValues): ProductFieldsInput {
  return {
    name: values.name.trim(),
    description: values.description?.trim() ?? '',
    category_id: values.category_id ?? null,
    brand_id: values.brand_id ?? null,
    unit_id: values.unit_id,
    tax_class_id: values.tax_class_id ?? null,
    track_stock: values.track_stock,
    status: values.status,
    has_variants: values.has_variants,
  };
}
