import { useQuery } from '@tanstack/react-query';
import { Select } from 'antd';
import { useEffect, useState } from 'react';
import { customerKeys, customersApi } from '@/modules/customers/api/customersApi';

export interface ChosenCustomer {
  id: string;
  name: string;
  approved: boolean;
}

/** Find a customer by name, code, phone or GSTIN; empty means walk-in. */
export function CustomerPicker({
  value,
  onChange,
  placeholder = 'Walk-in customer (search to choose one)',
  id,
}: {
  value: ChosenCustomer | null;
  onChange: (c: ChosenCustomer | null) => void;
  placeholder?: string;
  id?: string;
}) {
  const [text, setText] = useState('');
  const [q, setQ] = useState('');
  useEffect(() => {
    const t = setTimeout(() => {
      setQ(text.trim());
    }, 300);
    return () => {
      clearTimeout(t);
    };
  }, [text]);
  const params = { q, page_size: '10', sort: 'name', status: 'active' };
  const customers = useQuery({
    queryKey: customerKeys.list(params),
    queryFn: () => customersApi.customers(params),
    enabled: q !== '',
    staleTime: 30_000,
  });
  const items = customers.data?.items ?? [];
  return (
    <Select<string>
      aria-label="Customer"
      allowClear
      showSearch={{ filterOption: false, onSearch: setText, searchValue: text }}
      id={id}
      placeholder={placeholder}
      loading={customers.isFetching}
      value={value?.id}
      style={{ width: '100%' }}
      notFoundContent={q === '' ? 'Type a name, phone or code.' : 'No customers found.'}
      options={
        items.length === 0 && value !== null
          ? [{ value: value.id, label: value.name }]
          : items.map((c) => ({
              value: c.id,
              label: `${c.name}${c.phone === null ? '' : ` · ${c.phone}`}${c.approval_status === 'approved' ? '' : ' (not approved for credit)'}`,
            }))
      }
      onChange={(id) => {
        const c = items.find((x) => x.id === id);
        onChange(
          c === undefined
            ? null
            : { id: c.id, name: c.name, approved: c.approval_status === 'approved' },
        );
      }}
      onClear={() => {
        onChange(null);
      }}
    />
  );
}
