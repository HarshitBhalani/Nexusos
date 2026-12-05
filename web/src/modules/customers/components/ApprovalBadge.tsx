import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import type { ApprovalStatus } from '../api/customersApi';

export function ApprovalBadge({ status }: { status: ApprovalStatus }) {
  switch (status) {
    case 'approved':
      return <NxStatusBadge label="Approved" tone="success" />;
    case 'rejected':
      return <NxStatusBadge label="Rejected" tone="danger" />;
    default:
      return <NxStatusBadge label="Pending approval" tone="warning" />;
  }
}
