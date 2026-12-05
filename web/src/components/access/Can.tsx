import type { ReactNode } from 'react';
import { ErrorState } from '@/components/feedback/ErrorState';
import { usePermission } from '@/hooks/usePermission';

export interface CanProps {
  permission: string;
  children: ReactNode;
  /** Rendered when the permission is missing. Defaults to nothing. */
  fallback?: ReactNode;
}

/** Renders children only when the user holds `permission`. UI visibility only. */
export function Can({ permission, children, fallback = null }: CanProps) {
  return usePermission(permission) ? children : fallback;
}

/** Page-level gate: shows the standard 403 state when the permission is missing. */
export function RequirePermission({
  permission,
  children,
}: {
  permission: string | undefined;
  children: ReactNode;
}) {
  const allowed = usePermission(permission);
  return allowed ? children : <ErrorState kind="forbidden" />;
}
