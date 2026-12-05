import { data, type LoaderFunctionArgs } from 'react-router';
import { isWorkspace } from '@/constants/workspaces';

/**
 * Route loader guard: unknown workspaces in the URL are a 404.
 * Tenant membership is checked by TenantGate.
 */
export function requireWorkspace({ params }: LoaderFunctionArgs): null {
  if (!isWorkspace(params.workspace)) {
    // eslint-disable-next-line @typescript-eslint/only-throw-error -- React Router expects thrown data responses.
    throw data(null, { status: 404, statusText: 'Not Found' });
  }
  return null;
}
