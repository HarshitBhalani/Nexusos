import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef, useState } from 'react';
import { Outlet } from 'react-router';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { FullPageLoader } from '@/components/feedback/FullPageLoader';
import { OfflineBanner } from '@/components/feedback/OfflineBanner';
import { isSessionEndedError, refreshSession } from '@/services/auth/session';
import { useAuthStore } from '@/stores/authStore';

/**
 * Restores the session once on app load: POST /auth/refresh turns the httpOnly refresh cookie
 * into an in-memory access token. 401 means signed out; other failures offer a retry.
 */
function useSessionRestore(): { error: unknown; retry: () => void } {
  const status = useAuthStore((state) => state.status);
  const [error, setError] = useState<unknown>(null);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (status !== 'unknown') {
      return;
    }
    let cancelled = false;
    // Single-flight: StrictMode's double effect shares the same request.
    refreshSession().catch((caught: unknown) => {
      if (cancelled) {
        return;
      }
      if (isSessionEndedError(caught)) {
        useAuthStore.getState().signOut('session-ended');
      } else {
        setError(caught);
      }
    });
    return () => {
      cancelled = true;
    };
  }, [status, attempt]);

  return {
    error,
    retry: () => {
      setError(null);
      setAttempt((value) => value + 1);
    },
  };
}

/** Top-level layout shared by every route, including error pages. */
export function RootLayout() {
  const status = useAuthStore((state) => state.status);
  const queryClient = useQueryClient();
  const { error, retry } = useSessionRestore();

  // Nothing cached for one user may be shown to the next. Only a real sign-out clears the
  // cache: starting signed out has nothing to hide, and clearing then would drop queries that
  // public pages (e.g. an invitation) have just started.
  const previousStatus = useRef(status);
  useEffect(() => {
    if (status === 'signedOut' && previousStatus.current === 'authenticated') {
      queryClient.clear();
    }
    previousStatus.current = status;
  }, [status, queryClient]);

  let content = <Outlet />;
  if (status === 'unknown') {
    content =
      error === null ? (
        <FullPageLoader label="Loading NexusOS…" />
      ) : (
        <main>
          <ApiErrorState error={error} onRetry={retry} showNavigation={false} />
        </main>
      );
  }

  return (
    <>
      <OfflineBanner />
      {content}
    </>
  );
}
