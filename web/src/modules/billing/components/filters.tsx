import { DatePicker, Tag } from 'antd';
import dayjs from 'dayjs';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import type { ListController } from '@/components/tables/useListState';
import { useMyBranches } from '@/hooks/useMyBranches';

const DAY = 'YYYY-MM-DD';

/** Optional branch filter over the branches the user works in. */
export function BranchFilter({ list }: { list: ListController }) {
  const branches = useMyBranches();
  return (
    <FilterSelect
      list={list}
      name="branch_id"
      label="Branch"
      loading={branches.isPending}
      options={(branches.data ?? []).map((b) => ({ value: b.id, label: `${b.name} (${b.code})` }))}
    />
  );
}

/** `from`/`to` date filters (inclusive calendar dates). */
export function DateRangeFilter({
  list,
  label = 'Dates',
}: {
  list: ListController;
  label?: string;
}) {
  const { from, to } = list.state.filters;
  return (
    <DatePicker.RangePicker
      aria-label={label}
      format="D MMM YYYY"
      allowEmpty={[true, true]}
      value={[from === undefined ? null : dayjs(from), to === undefined ? null : dayjs(to)]}
      onChange={(range) => {
        list.update({
          filters: { from: range?.[0]?.format(DAY) ?? '', to: range?.[1]?.format(DAY) ?? '' },
        });
      }}
    />
  );
}

/** A removable tag for a filter set by a link (customer, invoice, till session). */
export function LinkedFilterTag({
  list,
  name,
  label,
}: {
  list: ListController;
  name: string;
  label: string;
}) {
  if (list.state.filters[name] === undefined) {
    return null;
  }
  return (
    <Tag
      closable
      onClose={() => {
        list.update({ filters: { [name]: '' } });
      }}
    >
      {label}
    </Tag>
  );
}
