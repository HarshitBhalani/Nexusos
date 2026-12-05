import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import type { ExportJob, ImportRowStatus, ImportStatus } from '../api/dataioApi';

const IMPORT: Readonly<
  Record<ImportStatus, [string, 'success' | 'warning' | 'danger' | 'info' | 'neutral']>
> = {
  queued: ['Queued', 'neutral'],
  validating: ['Checking', 'info'],
  validated: ['Ready to import', 'warning'],
  committing: ['Importing', 'info'],
  completed: ['Completed', 'success'],
  failed: ['Failed', 'danger'],
};

export function ImportStatusBadge({ status }: { status: ImportStatus }) {
  const [label, tone] = IMPORT[status];
  return <NxStatusBadge label={label} tone={tone} />;
}

const ROW: Readonly<
  Record<ImportRowStatus, [string, 'success' | 'warning' | 'danger' | 'info' | 'neutral']>
> = {
  valid: ['Ready', 'info'],
  error: ['Error', 'danger'],
  committed: ['Imported', 'success'],
  skipped: ['Skipped', 'neutral'],
  failed: ['Failed', 'danger'],
};

export function RowStatusBadge({ status }: { status: ImportRowStatus }) {
  const [label, tone] = ROW[status];
  return <NxStatusBadge label={label} tone={tone} />;
}

const EXPORT: Readonly<
  Record<ExportJob['status'], [string, 'success' | 'danger' | 'info' | 'neutral']>
> = {
  queued: ['Queued', 'neutral'],
  running: ['Running', 'info'],
  completed: ['Ready', 'success'],
  failed: ['Failed', 'danger'],
};

export function ExportStatusBadge({ status }: { status: ExportJob['status'] }) {
  const [label, tone] = EXPORT[status];
  return <NxStatusBadge label={label} tone={tone} />;
}
