import { isRouteErrorResponse, useRouteError } from 'react-router';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { ApiError } from '@/services/api';
import { errorKindFromApiError, errorKindFromStatus, type ErrorKind } from './errorCatalog';
import { ErrorState } from './ErrorState';

function reload(): void {
  window.location.reload();
}

/** errorElement for routes: turns loader, action and render errors into an error page. */
export function RouteErrorBoundary() {
  const error = useRouteError();
  const isOnline = useOnlineStatus();

  let kind: ErrorKind = 'server';
  let requestId: string | undefined;

  if (isRouteErrorResponse(error)) {
    kind = errorKindFromStatus(error.status);
  } else if (error instanceof ApiError) {
    kind = errorKindFromApiError(error, isOnline);
    requestId = error.requestId;
  } else {
    // Unexpected render error: keep details out of the UI, but visible to developers.
    console.error(error);
  }

  return <ErrorState kind={kind} requestId={requestId} onRetry={reload} />;
}
