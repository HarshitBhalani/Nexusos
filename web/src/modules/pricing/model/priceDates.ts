import dayjs from 'dayjs';

/**
 * The API stores date ranges as [effective_from, effective_to) — the end date is not
 * included. People think in "last day", so the UI asks for the last day and converts.
 */

const DATE = 'YYYY-MM-DD';

/** Inclusive last day → exclusive end for the API; null stays open-ended. */
export function endFromLastDay(lastDay: string | null | undefined): string | null {
  return lastDay === null || lastDay === undefined || lastDay === ''
    ? null
    : dayjs(lastDay).add(1, 'day').format(DATE);
}

/** Exclusive end from the API → inclusive last day for display and forms. */
export function lastDayFromEnd(end: string | null): string | null {
  return end === null ? null : dayjs(end).subtract(1, 'day').format(DATE);
}

export function todayDate(): string {
  return dayjs().format(DATE);
}

/** Where a dated range stands on `today` (all `YYYY-MM-DD`). */
export function rangeState(
  from: string,
  end: string | null,
  today: string = todayDate(),
): 'scheduled' | 'current' | 'ended' {
  if (from > today) {
    return 'scheduled';
  }
  if (end !== null && end <= today) {
    return 'ended';
  }
  return 'current';
}

/** "From 1 Apr 2026", "1 Apr 2026 – 30 Jun 2026" (last day shown inclusive). */
export function describeRange(from: string, end: string | null): string {
  const start = dayjs(from).format('D MMM YYYY');
  const last = lastDayFromEnd(end);
  return last === null ? `From ${start}` : `${start} – ${dayjs(last).format('D MMM YYYY')}`;
}
