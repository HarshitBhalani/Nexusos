import { Select } from 'antd';
import { useMyBranches } from '@/hooks/useMyBranches';

/** One of the user's branches, or (with `everyBranch`) any active branch (GET /me/branches). */
export function BranchSelect({
  value,
  onChange,
  exclude,
  id,
  disabled,
  placeholder = 'Choose a branch',
  width,
  everyBranch = false,
}: {
  value?: string | undefined;
  onChange?: (value: string) => void;
  /** A branch that can't be chosen (the other side of a transfer). */
  exclude?: string | undefined;
  id?: string;
  disabled?: boolean;
  placeholder?: string;
  width?: number;
  everyBranch?: boolean;
}) {
  const branches = useMyBranches(everyBranch);
  return (
    <Select<string>
      id={id}
      aria-label={placeholder}
      value={value}
      onChange={(v) => onChange?.(v)}
      disabled={disabled}
      placeholder={placeholder}
      loading={branches.isPending}
      showSearch={{ optionFilterProp: 'label' }}
      style={width === undefined ? undefined : { width }}
      options={(branches.data ?? [])
        .filter((b) => b.id !== exclude)
        .map((b) => ({ value: b.id, label: `${b.name} (${b.code})` }))}
    />
  );
}
