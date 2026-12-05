import type { FormInstance, FormRule } from 'antd';
import type { z } from 'zod';
import { ApiError, fieldErrors, toApiError } from '@/services/api';

/** AntD rule that validates one field with a Zod schema (keeps client rules equal to the contract). */
export function zodRule(schema: z.ZodType): FormRule {
  return {
    validator: async (_rule, value: unknown) => {
      const result = await schema.safeParseAsync(value === '' ? undefined : value);
      if (!result.success) {
        throw new Error(result.error.issues[0]?.message ?? 'Invalid value');
      }
    },
  };
}

/**
 * Form path of a contract field name: `address.city` → [address, city],
 * `variants[2].sku` → [variants, 2, sku].
 */
export function fieldPath(field: string): (string | number)[] {
  return field.split('.').flatMap((part) => {
    const match = /^([^[]+)((?:\[\d+\])+)$/.exec(part);
    if (match === null) {
      return [part];
    }
    const indexes = [...(match[2] ?? '').matchAll(/\[(\d+)\]/g)].map((m) => Number(m[1]));
    return [match[1] ?? part, ...indexes];
  });
}

/**
 * Puts `details.fields` from a VALIDATION_FAILED response onto the form.
 * Field names are the contract's snake_case names; `address.city` maps to a nested path.
 * Returns messages for fields the form does not show, so the caller can display them.
 */
export function applyServerFieldErrors(
  form: FormInstance,
  error: unknown,
  formFields: readonly string[],
): string[] {
  if (!(error instanceof ApiError)) {
    return [];
  }
  const known: { name: (string | number)[]; errors: string[] }[] = [];
  const unknown: string[] = [];
  for (const [field, message] of Object.entries(fieldErrors(error))) {
    if (formFields.includes(field) || formFields.includes(field.replace(/\[\d+\]/g, '[]'))) {
      known.push({ name: fieldPath(field), errors: [message] });
    } else {
      unknown.push(message);
    }
  }
  form.setFields(known);
  return unknown;
}

export function formatWait(seconds: number): string {
  if (seconds < 60) {
    return `${String(seconds)} second${seconds === 1 ? '' : 's'}`;
  }
  const minutes = Math.ceil(seconds / 60);
  return `${String(minutes)} minute${minutes === 1 ? '' : 's'}`;
}

/** User-facing message for an auth/form error, including the Retry-After wait when given. */
export function describeFormError(error: unknown): string {
  const apiError = toApiError(error);
  const wait =
    apiError.retryAfterSeconds === undefined
      ? ''
      : ` Try again in ${formatWait(apiError.retryAfterSeconds)}.`;
  switch (apiError.code) {
    case 'ACCOUNT_LOCKED':
      return `Too many failed sign-in attempts, so this account is temporarily locked.${wait === '' ? ' Try again later.' : wait}`;
    case 'RATE_LIMITED':
      return `Too many requests.${wait === '' ? ' Please wait a moment and try again.' : wait}`;
    case 'INVALID_CREDENTIALS':
      return 'Incorrect email or password.';
    case 'VALIDATION_FAILED':
      return 'Some details need fixing. Check the highlighted fields.';
    case 'VERSION_CONFLICT':
      return 'Someone else changed this record. The latest version has been loaded; review it and save again.';
    case 'NETWORK_ERROR':
    case 'REQUEST_TIMEOUT':
      return 'Could not reach the server. Check your connection and try again.';
    default:
      return apiError.message;
  }
}

/** AntD rule: the field must equal another field (e.g. password confirmation). */
export function matchesFieldRule(otherField: string, message: string): FormRule {
  return ({ getFieldValue }) => ({
    validator: (_rule, value: unknown) =>
      value === getFieldValue(otherField) ? Promise.resolve() : Promise.reject(new Error(message)),
  });
}
