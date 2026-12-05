import { Tag } from 'antd';

type Tone = 'success' | 'warning' | 'danger' | 'info' | 'neutral';

const COLORS: Readonly<Record<Tone, string | undefined>> = {
  success: 'green',
  warning: 'gold',
  danger: 'red',
  info: 'blue',
  neutral: undefined,
};

/** A status as a coloured tag. Pass the tone explicitly; colour is never the only signal. */
export function NxStatusBadge({ label, tone }: { label: string; tone: Tone }) {
  return <Tag color={COLORS[tone]}>{label}</Tag>;
}

/** active/inactive/archived in one tag. */
export function RecordStatus({
  status,
  archivedAt,
}: {
  status?: 'active' | 'inactive';
  archivedAt: string | null;
}) {
  if (archivedAt !== null) {
    return <NxStatusBadge label="Archived" tone="neutral" />;
  }
  return status === 'inactive' ? (
    <NxStatusBadge label="Inactive" tone="warning" />
  ) : (
    <NxStatusBadge label="Active" tone="success" />
  );
}
