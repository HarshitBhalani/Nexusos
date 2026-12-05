import { z } from 'zod';
import { cleanMoneyInput, MONEY_PATTERN } from '@/utils/money';
import type { RecordStatusValue, Variant, VariantInput } from '../api/catalogApi';

/** Rules from VariantInput in the contract. */
export const variantRules = {
  name: z
    .string({ error: 'Enter a variant name.' })
    .trim()
    .min(1, 'Enter a variant name.')
    .max(120, 'Use at most 120 characters.'),
  sku: z
    .string()
    .regex(/^[A-Za-z0-9][A-Za-z0-9._/-]{0,39}$/, 'Use up to 40 letters, digits, . _ / or -.')
    .optional(),
  barcode: z
    .string()
    .regex(/^[A-Za-z0-9-]{4,48}$/, 'Use 4–48 letters, digits or hyphens.')
    .optional(),
  price: z
    .string({ error: 'Enter the price.' })
    .regex(MONEY_PATTERN, 'Enter an amount like 120 or 120.50.'),
  optionalMoney: z.string().regex(MONEY_PATTERN, 'Enter an amount like 120 or 120.50.').optional(),
};

export interface VariantFormValues {
  name?: string;
  sku?: string;
  barcode?: string;
  standard_price: string;
  mrp?: string;
  cost_price?: string;
  status?: RecordStatusValue;
}

const blank = (value: string | undefined) =>
  value === undefined || value.trim() === '' ? undefined : value.trim();

export function toVariantInput(values: VariantFormValues, named: boolean): VariantInput {
  const mrp = blank(values.mrp);
  const cost = blank(values.cost_price);
  return {
    name: named ? values.name?.trim() : undefined,
    sku: blank(values.sku),
    barcode: blank(values.barcode) ?? null,
    standard_price: cleanMoneyInput(values.standard_price),
    mrp: mrp === undefined ? null : cleanMoneyInput(mrp),
    cost_price: cost === undefined ? null : cleanMoneyInput(cost),
    status: values.status,
  };
}

/** Contract field names under a prefix, for mapping server errors onto the form. */
export const VARIANT_FIELD_NAMES = [
  'name',
  'sku',
  'barcode',
  'standard_price',
  'mrp',
  'cost_price',
  'status',
] as const;

/** The full input for an existing variant (variant updates replace every field). */
export function variantAsInput(variant: Variant): VariantInput {
  return {
    name: variant.name === '' ? undefined : variant.name,
    sku: variant.sku,
    barcode: variant.barcode,
    attributes: variant.attributes,
    standard_price: variant.standard_price,
    mrp: variant.mrp,
    cost_price: variant.cost_price,
    status: variant.status,
  };
}
