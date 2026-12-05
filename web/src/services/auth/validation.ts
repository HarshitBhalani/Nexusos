import { z } from 'zod';

/** Client-side rules mirroring the request schemas in server/api/openapi.yaml. */

export const emailRule = z
  .string({ error: 'Enter your email address.' })
  .trim()
  .min(1, 'Enter your email address.')
  .max(254, 'Email is too long.')
  .pipe(z.email('Enter a valid email address.'));

export const newPasswordRule = z
  .string({ error: 'Enter a password.' })
  .min(10, 'Use at least 10 characters.')
  .max(128, 'Use at most 128 characters.');

export const loginPasswordRule = z
  .string({ error: 'Enter your password.' })
  .min(1, 'Enter your password.')
  .max(128, 'Password is too long.');

export const otpRule = z
  .string({ error: 'Enter the 6-digit code.' })
  .regex(/^[0-9]{6}$/, 'Enter the 6-digit code.');

export const registerSchema = z.object({
  owner_name: z
    .string({ error: 'Enter your name.' })
    .trim()
    .min(1, 'Enter your name.')
    .max(120, 'Use at most 120 characters.'),
  email: emailRule,
  phone: z
    .string()
    .regex(/^\+?[0-9]{7,15}$/, 'Enter 7–15 digits, optionally starting with +.')
    .optional(),
  password: newPasswordRule,
  business_name: z
    .string({ error: 'Enter your business name.' })
    .trim()
    .min(2, 'Use at least 2 characters.')
    .max(120, 'Use at most 120 characters.'),
  country: z
    .string()
    .regex(/^[A-Z]{2}$/, 'Use a 2-letter country code, e.g. IN.')
    .optional(),
  state: z.string().max(80, 'Use at most 80 characters.').optional(),
  city: z.string().max(80, 'Use at most 80 characters.').optional(),
  accept_terms: z.literal(true, { error: 'You must accept the terms to continue.' }),
});
