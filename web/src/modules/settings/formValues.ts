import type { Address, AddressInput } from '@/services/tenant/tenantApi';

/** Trims a text input; empty becomes undefined so optional fields are omitted from the body. */
export function optionalText(value: string | null | undefined): string | undefined {
  const trimmed = value?.trim();
  return trimmed === undefined || trimmed === '' ? undefined : trimmed;
}

export interface AddressFormValues {
  line1?: string;
  line2?: string;
  city?: string;
  state?: string;
  postal_code?: string;
  country?: string;
}

/** Form address → request body. Omitted entirely when every line is empty. */
export function toAddressInput(values: AddressFormValues | undefined): AddressInput | undefined {
  if (values === undefined) {
    return undefined;
  }
  const address: AddressInput = {
    line1: optionalText(values.line1),
    line2: optionalText(values.line2),
    city: optionalText(values.city),
    state: optionalText(values.state),
    postal_code: optionalText(values.postal_code),
    country: optionalText(values.country)?.toUpperCase(),
  };
  return Object.values(address).some((value) => value !== undefined) ? address : undefined;
}

/** Response address → form values. */
export function toAddressForm(address: Address): AddressFormValues {
  return {
    line1: address.line1 ?? undefined,
    line2: address.line2 ?? undefined,
    city: address.city ?? undefined,
    state: address.state ?? undefined,
    postal_code: address.postal_code ?? undefined,
    country: address.country ?? undefined,
  };
}

/** One-line summary of an address for tables. */
export function formatAddress(address: Address): string {
  return [address.line1, address.city, address.state, address.postal_code]
    .filter((part): part is string => typeof part === 'string' && part !== '')
    .join(', ');
}

export const ADDRESS_FIELD_NAMES = [
  'address.line1',
  'address.line2',
  'address.city',
  'address.state',
  'address.postal_code',
  'address.country',
] as const;
