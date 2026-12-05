import { Select } from 'antd';
import type { ListController } from './useListState';

/**
 * Live (default) / live and archived / archived only, stored as the API's `include_archived`
 * and `archived` filters. The list spec must declare both.
 */
export function ArchiveScopeSelect({ list }: { list: ListController }) {
  const { filters } = list.state;
  const value =
    filters.archived === 'true' ? 'archived' : filters.include_archived === 'true' ? 'all' : 'live';
  return (
    <Select
      aria-label="Archived records"
      value={value}
      style={{ width: 170 }}
      options={[
        { value: 'live', label: 'Live only' },
        { value: 'all', label: 'Live and archived' },
        { value: 'archived', label: 'Archived only' },
      ]}
      onChange={(next) => {
        list.update({
          filters: {
            archived: next === 'archived' ? 'true' : '',
            include_archived: next === 'all' ? 'true' : '',
          },
        });
      }}
    />
  );
}
