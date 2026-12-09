import { Link } from 'react-router';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';

const PATHS: Readonly<Record<string, string>> = {
  invoice: 'billing/invoices',
  payment: 'billing/payments',
  credit_note: 'billing/credit-notes',
  // Refund entries point at the refund row, which has no page; they render as plain text.
};

/** A link to a billing document's page, shown in monospace. */
export function DocLink({ type, id, children }: { type: string; id: string; children: string }) {
  const to = useWorkspacePath();
  const base = PATHS[type];
  if (base === undefined) {
    return <span className="nx-mono">{children}</span>;
  }
  return (
    <Link to={to(`${base}/${id}`)} className="nx-mono">
      {children}
    </Link>
  );
}
