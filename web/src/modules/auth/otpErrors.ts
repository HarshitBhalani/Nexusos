import { describeFormError } from '@/components/forms/formErrors';
import { toApiError } from '@/services/api';

/**
 * Message for a failed code check (registration verify, password reset).
 * OTP_INVALID includes `details.attempts_remaining` when the server sends it.
 */
export function describeOtpError(error: unknown): string {
  const apiError = toApiError(error);
  switch (apiError.code) {
    case 'OTP_INVALID': {
      const remaining = apiError.details?.attempts_remaining;
      if (typeof remaining === 'number') {
        return `That code is not correct. ${String(remaining)} attempt${remaining === 1 ? '' : 's'} left.`;
      }
      return 'That code is not correct.';
    }
    case 'OTP_EXPIRED':
      return 'That code has expired. Request a new one.';
    case 'OTP_ATTEMPTS_EXCEEDED':
      return 'Too many incorrect attempts. Request a new code.';
    case 'REGISTRATION_NOT_FOUND':
      return 'This sign-up has expired. Please start again.';
    default:
      return describeFormError(error);
  }
}
