import { useCallback, useEffect, useRef, useState } from 'react';
import { onboardingApi, type StepKey } from '../api/onboardingApi';

export type DraftStatus = 'idle' | 'pending' | 'saving' | 'saved' | 'error';

export const DRAFT_DELAY_MS = 2000;

/**
 * Autosaves a step's form values as a server draft, 2 s after the last change, so a
 * half-filled step survives a reload or another device. A pending save is sent on unmount;
 * `cancel` drops it (call it before completing the step, which clears the draft).
 */
export function useDraftAutosave(key: StepKey, delayMs = DRAFT_DELAY_MS) {
  const [status, setStatus] = useState<DraftStatus>('idle');
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const pending = useRef<Record<string, unknown> | null>(null);
  const mounted = useRef(true);

  const save = useCallback(
    (values: Record<string, unknown>) => {
      pending.current = null;
      if (mounted.current) {
        setStatus('saving');
      }
      onboardingApi.saveDraft(key, values).then(
        () => {
          if (mounted.current) {
            setStatus('saved');
          }
        },
        () => {
          // A lost draft only costs retyping; the form itself still works.
          if (mounted.current) {
            setStatus('error');
          }
        },
      );
    },
    [key],
  );

  const clearTimer = () => {
    if (timer.current !== null) {
      clearTimeout(timer.current);
      timer.current = null;
    }
  };

  const schedule = useCallback(
    (values: Record<string, unknown>) => {
      pending.current = values;
      setStatus('pending');
      clearTimer();
      timer.current = setTimeout(() => {
        timer.current = null;
        if (pending.current !== null) {
          save(pending.current);
        }
      }, delayMs);
    },
    [delayMs, save],
  );

  const cancel = useCallback(() => {
    clearTimer();
    pending.current = null;
    setStatus('idle');
  }, []);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      clearTimer();
      if (pending.current !== null) {
        save(pending.current);
      }
    };
  }, [save]);

  return { status, schedule, cancel };
}

export const DRAFT_STATUS_TEXT: Readonly<Record<DraftStatus, string>> = {
  idle: '',
  pending: 'Unsaved changes',
  saving: 'Saving draft…',
  saved: 'Draft saved',
  error: "Couldn't save the draft",
};
