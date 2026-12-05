import { create } from 'zustand';
import { persist } from 'zustand/middleware';

interface UiState {
  siderCollapsed: boolean;
  mobileNavOpen: boolean;
  toggleSider: () => void;
  setMobileNavOpen: (open: boolean) => void;
}

/**
 * Shell UI state. Sidebar collapse is remembered per browser for now;
 * per-user sync arrives with Phase 2 preferences.
 */
export const useUiStore = create<UiState>()(
  persist(
    (set) => ({
      siderCollapsed: false,
      mobileNavOpen: false,
      toggleSider: () => {
        set((state) => ({ siderCollapsed: !state.siderCollapsed }));
      },
      setMobileNavOpen: (open) => {
        set({ mobileNavOpen: open });
      },
    }),
    {
      name: 'nx-ui',
      version: 1,
      partialize: (state) => ({ siderCollapsed: state.siderCollapsed }),
    },
  ),
);
