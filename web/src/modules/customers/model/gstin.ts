/**
 * GSTIN check (same rules as the server's org.ValidGSTIN): format, state code 01–38 or 97,
 * and the mod-36 check character. The server stays the authority; this only gives early feedback.
 */

const PATTERN = /^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$/;
const ALPHABET = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ';

function checkChar(body: string): string {
  let sum = 0;
  for (let i = 0; i < body.length; i += 1) {
    const value = ALPHABET.indexOf(body.charAt(i));
    const product = value * (i % 2 === 1 ? 2 : 1);
    sum += Math.floor(product / 36) + (product % 36);
  }
  return ALPHABET.charAt((36 - (sum % 36)) % 36);
}

/** The state code of a valid GSTIN, or null. */
export function gstinStateCode(gstin: string): string | null {
  if (!PATTERN.test(gstin)) {
    return null;
  }
  const state = Number(gstin.slice(0, 2));
  if (!((state >= 1 && state <= 38) || state === 97)) {
    return null;
  }
  return gstin.charAt(14) === checkChar(gstin.slice(0, 14)) ? gstin.slice(0, 2) : null;
}
