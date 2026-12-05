import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { toApiError } from '@/services/api';
import { errorKindFromApiError } from './errorCatalog';
import { ErrorState } from './ErrorState';

export interface ApiErrorStateProps {
  error: unknown;
  onRetry?: () => void;
  compact?: boolean;
  showNavigation?: boolean;
}

/** Renders any failed API call with the matching error page content. */
export function ApiErrorState({ error, onRetry, compact, showNavigation }: ApiErrorStateProps) {
  const isOnline = useOnlineStatus();
  const apiError = toApiError(error);
  const kind = errorKindFromApiError(apiError, isOnline);
  return (
    <ErrorState
      kind={kind}
      requestId={apiError.requestId}
      onRetry={onRetry}
      compact={compact ?? false}
      showNavigation={showNavigation ?? true}
    />
  );
}
