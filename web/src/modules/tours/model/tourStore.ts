import { create } from 'zustand';
import type { TourKey } from './tours';

interface TourStoreState {
  /** The tour on screen, if any. */
  active: TourKey | null;
  start: (key: TourKey) => void;
  stop: () => void;
}

/** Which guided tour is running. One at a time; started from the dashboard or account menu. */
export const useTourStore = create<TourStoreState>()((set) => ({
  active: null,
  start: (key) => {
    set({ active: key });
  },
  stop: () => {
    set({ active: null });
  },
}));
