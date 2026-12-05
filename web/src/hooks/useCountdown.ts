import { useEffect, useState } from 'react';

/** Whole seconds remaining until `targetIso` (0 once passed), updated every second. */
export function useCountdown(targetIso: string | null | undefined): number {
  const target = targetIso == null ? Number.NaN : Date.parse(targetIso);
  const [now, setNow] = useState(() => Date.now());
  const remaining = Number.isNaN(target) ? 0 : Math.max(0, Math.ceil((target - now) / 1000));
  const running = remaining > 0;

  useEffect(() => {
    if (!running) {
      return undefined;
    }
    const timer = window.setInterval(() => {
      setNow(Date.now());
    }, 1000);
    return () => {
      window.clearInterval(timer);
    };
  }, [running, target]);

  return remaining;
}
