import { Tour, type TourProps } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { useMyPermissions } from '@/hooks/usePermission';
import { useSaveTour } from '../hooks/useTours';
import { useTourStore } from '../model/tourStore';
import { findAnchor, stepsFor, TOURS } from '../model/tours';

/**
 * Renders the running guided tour (mounted once in the app shell). Reaching the last step
 * counts as completed; closing earlier counts as dismissed. Either way it isn't offered again.
 */
export function TourHost() {
  const active = useTourStore((state) => state.active);
  const stop = useTourStore((state) => state.stop);
  const permissions = useMyPermissions().data;
  const save = useSaveTour();
  const [current, setCurrent] = useState(0);

  // A tour left running must not reappear for the next person who signs in.
  useEffect(() => stop, [stop]);

  const steps = useMemo<NonNullable<TourProps['steps']>>(() => {
    if (active === null) {
      return [];
    }
    return stepsFor(TOURS[active], permissions, (anchor) => findAnchor(anchor) !== null).map(
      (step) => {
        const anchor = step.anchor;
        return {
          title: step.title,
          description: step.description,
          target: anchor === undefined ? null : () => findAnchor(anchor) ?? document.body,
        };
      },
    );
  }, [active, permissions]);

  if (active === null || steps.length === 0) {
    return null;
  }

  return (
    <Tour
      open
      steps={steps}
      current={current}
      onChange={setCurrent}
      onClose={(at) => {
        save.mutate({ key: active, status: at >= steps.length - 1 ? 'completed' : 'dismissed' });
        setCurrent(0);
        stop();
      }}
    />
  );
}
