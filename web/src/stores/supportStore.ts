import { create } from 'zustand';

export interface ActiveSupportSession {
  grantId: string;
  tenantId: string;
  tenantName: string;
  tenantSlug: string;
  scope: 'read' | 'write';
  expiresAt: string;
}

const STORAGE_KEY = 'nexusos:support_grant';

function loadInitial(): ActiveSupportSession | null {
  try {
    const raw = window.sessionStorage.getItem(STORAGE_KEY);
    if (raw === null) {
      return null;
    }
    const parsed = JSON.parse(raw) as Partial<ActiveSupportSession>;
    if (
      typeof parsed.grantId === 'string' &&
      typeof parsed.tenantId === 'string' &&
      typeof parsed.tenantSlug === 'string' &&
      typeof parsed.expiresAt === 'string' &&
      (parsed.scope === 'read' || parsed.scope === 'write')
    ) {
      if (Date.parse(parsed.expiresAt) > Date.now()) {
        return {
          grantId: parsed.grantId,
          tenantId: parsed.tenantId,
          tenantName: typeof parsed.tenantName === 'string' ? parsed.tenantName : parsed.tenantSlug,
          tenantSlug: parsed.tenantSlug,
          scope: parsed.scope,
          expiresAt: parsed.expiresAt,
        };
      }
      window.sessionStorage.removeItem(STORAGE_KEY);
    }
  } catch {
    // Ignore storage errors in tests / restricted browsers.
  }
  return null;
}

interface SupportState {
  active: ActiveSupportSession | null;
  enterSupport: (session: ActiveSupportSession) => void;
  exitSupport: () => void;
}

export const useSupportStore = create<SupportState>()((set) => ({
  active: loadInitial(),
  enterSupport: (session) => {
    try {
      window.sessionStorage.setItem(STORAGE_KEY, JSON.stringify(session));
    } catch {
      // Ignore storage errors.
    }
    set({ active: session });
  },
  exitSupport: () => {
    try {
      window.sessionStorage.removeItem(STORAGE_KEY);
    } catch {
      // Ignore storage errors.
    }
    set({ active: null });
  },
}));

export function resetSupportStore(): void {
  useSupportStore.getState().exitSupport();
}
