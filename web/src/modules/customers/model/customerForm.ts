import { z } from 'zod';
import { canonicalDecimal, cleanMoneyInput, MONEY_PATTERN } from '@/utils/money';
import type {
  Customer,
  CustomerFields,
  CustomerStatus,
  CustomerType,
  GstRegistration,
} from '../api/customersApi';
import { gstinStateCode } from './gstin';

export interface CustomerFormValues {
  code?: string;
  name: string;
  legal_name?: string;
  type: CustomerType;
  group_id?: string;
  price_group_id?: string;
  phone?: string;
  email?: string;
  gst_registration: GstRegistration;
  gstin?: string;
  state_code?: string;
  credit_limit?: string;
  credit_days?: number | null;
  opening_balance?: string;
  status: CustomerStatus;
  notes?: string;
}

export const CUSTOMER_FIELD_NAMES = [
  'code',
  'name',
  'legal_name',
  'type',
  'group_id',
  'price_group_id',
  'phone',
  'email',
  'gst_registration',
  'gstin',
  'state_code',
  'credit_limit',
  'credit_days',
  'opening_balance',
  'status',
  'notes',
] as const;

export const customerRules = {
  code: z
    .string()
    .regex(/^[A-Za-z0-9][A-Za-z0-9-]{0,19}$/, 'Use up to 20 letters, digits or hyphens.')
    .optional(),
  name: z.string({ error: 'Enter a name.' }).trim().min(1, 'Enter a name.').max(200),
  phone: z
    .string()
    .regex(/^\+?[0-9 ().-]{7,20}$/, 'Enter 7–15 digits, optionally starting with +.')
    .optional(),
  email: z.email('Enter a valid email address.').optional(),
  gstin: z
    .string()
    .refine(
      (v) => gstinStateCode(v.trim().toUpperCase()) !== null,
      'Check the GSTIN: it is not valid.',
    )
    .optional(),
  stateCode: z
    .string()
    .regex(/^[0-9]{2}$/, 'Use the 2-digit GST state code, e.g. 27.')
    .optional(),
  money: z.string().regex(MONEY_PATTERN, 'Enter an amount like 50000 or 50000.50.').optional(),
  openingBalance: z
    .string()
    .regex(/^-?[0-9]{1,14}(\.[0-9]{1,2})?$/, 'Enter an amount; use a minus sign for an advance.')
    .optional(),
  notes: z.string().max(2000, 'Use at most 2000 characters.').optional(),
};

const text = (value: string | undefined) => {
  const trimmed = value?.trim() ?? '';
  return trimmed === '' ? null : trimmed;
};

/** Form values → contract fields. Empty optional values become null (cleared). */
export function toCustomerFields(values: CustomerFormValues): CustomerFields {
  const registered = values.gst_registration !== 'unregistered';
  const gstin = registered ? (text(values.gstin)?.toUpperCase() ?? null) : null;
  const credit = text(values.credit_limit);
  return {
    name: values.name.trim(),
    legal_name: text(values.legal_name),
    type: values.type,
    group_id: values.group_id ?? null,
    price_group_id: values.price_group_id ?? null,
    phone: text(values.phone),
    email: text(values.email),
    gst_registration: values.gst_registration,
    gstin,
    // Registered customers' state comes from the GSTIN.
    state_code: registered
      ? gstin === null
        ? null
        : gstinStateCode(gstin)
      : text(values.state_code),
    credit_limit: credit === null ? null : cleanMoneyInput(credit),
    credit_days: values.credit_days ?? null,
    opening_balance: text(values.opening_balance) ?? '0',
    status: values.status,
    notes: text(values.notes),
  };
}

export function customerFormValues(c: Customer): CustomerFormValues {
  return {
    code: c.code,
    name: c.name,
    legal_name: c.legal_name === '' ? undefined : c.legal_name,
    type: c.type,
    group_id: c.group?.id,
    price_group_id: c.price_group?.id,
    phone: c.phone ?? undefined,
    email: c.email ?? undefined,
    gst_registration: c.gst_registration,
    gstin: c.gstin ?? undefined,
    state_code: c.state_code ?? undefined,
    credit_limit: c.credit_limit ?? undefined,
    credit_days: c.credit_days,
    opening_balance: c.opening_balance,
    status: c.status,
    notes: c.notes === '' ? undefined : c.notes,
  };
}

const MONEY_KEYS: ReadonlySet<string> = new Set(['credit_limit', 'opening_balance']);

/** Only the fields whose value changed (PATCH semantics: absent = unchanged). */
export function changedFields(
  before: CustomerFields,
  after: CustomerFields,
): Partial<CustomerFields> {
  const out: Record<string, unknown> = {};
  for (const key of Object.keys(after) as (keyof CustomerFields)[]) {
    const a = after[key] ?? null;
    const b = before[key] ?? null;
    // Money comes back as "50000.00"; "50000" in the form is the same value.
    const same =
      MONEY_KEYS.has(key) && typeof a === 'string' && typeof b === 'string'
        ? canonicalDecimal(a) === canonicalDecimal(b)
        : a === b;
    if (!same) {
      out[key] = a;
    }
  }
  return out;
}
