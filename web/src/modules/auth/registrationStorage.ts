import { registrationSchema, type Registration } from '@/services/auth/schemas';

/**
 * The pending registration (id, email, resend/expiry times) survives a reload of the verify page.
 * sessionStorage is per tab and holds no secret: the code arrives by email.
 */
const KEY = 'nx-registration';

export function saveRegistration(registration: Registration): void {
  sessionStorage.setItem(KEY, JSON.stringify(registration));
}

export function loadRegistration(): Registration | null {
  const raw = sessionStorage.getItem(KEY);
  if (raw === null) {
    return null;
  }
  try {
    const parsed = registrationSchema.safeParse(JSON.parse(raw));
    return parsed.success ? parsed.data : null;
  } catch {
    return null;
  }
}

export function clearRegistration(): void {
  sessionStorage.removeItem(KEY);
}
