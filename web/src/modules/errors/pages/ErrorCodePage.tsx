import { useParams, useSearchParams } from 'react-router';
import { errorKindFromParam } from '@/components/feedback/errorCatalog';
import { ErrorState } from '@/components/feedback/ErrorState';
import styles from './ErrorPages.module.css';

/**
 * Standalone error page addressable by URL, e.g. /error/503 or /error/network.
 * Used when a flow must leave the current screen (and for reviewing every error page).
 * Optional ?request_id= is shown for support.
 */
export function ErrorCodePage() {
  const { code } = useParams();
  const [searchParams] = useSearchParams();
  const requestId = searchParams.get('request_id') ?? undefined;
  const kind = errorKindFromParam(code) ?? 'not-found';

  return (
    <main className={styles.page}>
      <ErrorState
        kind={kind}
        requestId={requestId}
        onRetry={() => {
          window.history.back();
        }}
      />
    </main>
  );
}

/** Catch-all for unknown URLs. */
export function NotFoundPage() {
  return (
    <main className={styles.page}>
      <ErrorState kind="not-found" />
    </main>
  );
}
