import dayjs from 'dayjs';

/** "5 Dec 2026, 14:05" in the browser's time zone; "—" for null. */
export function formatDateTime(value: string | null | undefined): string {
  return value === null || value === undefined ? '—' : dayjs(value).format('D MMM YYYY, HH:mm');
}

/** A calendar date (`YYYY-MM-DD`) as "5 Dec 2026"; "—" for null. */
export function formatDate(value: string | null | undefined): string {
  return value === null || value === undefined ? '—' : dayjs(value).format('D MMM YYYY');
}
