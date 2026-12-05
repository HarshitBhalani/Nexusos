import { CloseCircleOutlined, SearchOutlined } from '@ant-design/icons';
import { Button, Flex, Input, Select } from 'antd';
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { hasActiveFilters, splitFilter } from './listState';
import type { ListController } from './useListState';

const SEARCH_DELAY_MS = 300;

export interface NxFilterBarProps {
  list: ListController;
  searchPlaceholder?: string;
  /** False when the endpoint has no `q` parameter. Default true. */
  searchable?: boolean;
  /** Filter controls, e.g. FilterSelect. */
  children?: ReactNode;
  /** Right-aligned tools (saved views, column settings). */
  tools?: ReactNode;
}

/** Search box, filters and a "Clear" action, all bound to the URL. */
export function NxFilterBar({
  list,
  searchPlaceholder,
  searchable = true,
  children,
  tools,
}: NxFilterBarProps) {
  const urlQ = list.state.q;
  const [text, setText] = useState(urlQ);
  const typed = useRef(false);
  const { update } = list;

  // A saved view, "Clear" or back/forward changed the URL: show its search text.
  useEffect(() => {
    if (!typed.current) {
      setText(urlQ);
    }
  }, [urlQ]);

  useEffect(() => {
    if (!typed.current) {
      return undefined;
    }
    const timer = setTimeout(() => {
      typed.current = false;
      if (text.trim() !== urlQ.trim()) {
        update({ q: text.trim() }, { replace: true });
      }
    }, SEARCH_DELAY_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [text, urlQ, update]);

  return (
    <Flex wrap gap={8} align="center" justify="space-between" style={{ marginBottom: 12 }}>
      <Flex wrap gap={8} align="center" style={{ flex: 1 }}>
        {searchable && (
          <Input
            allowClear
            prefix={<SearchOutlined aria-hidden />}
            placeholder={searchPlaceholder ?? 'Search'}
            aria-label={searchPlaceholder ?? 'Search'}
            value={text}
            maxLength={100}
            style={{ width: 280, maxWidth: '100%' }}
            onChange={(event) => {
              typed.current = true;
              setText(event.target.value);
            }}
          />
        )}
        {children}
        {hasActiveFilters(list.state) && (
          <Button
            type="link"
            icon={<CloseCircleOutlined />}
            onClick={() => {
              typed.current = false;
              setText('');
              list.update({
                q: '',
                filters: Object.fromEntries(Object.keys(list.state.filters).map((k) => [k, ''])),
              });
            }}
          >
            Clear filters
          </Button>
        )}
      </Flex>
      {tools !== undefined && (
        <Flex gap={8} align="center">
          {tools}
        </Flex>
      )}
    </Flex>
  );
}

export interface FilterOption {
  value: string;
  label: string;
}

/** A Select bound to one URL filter. `multiple` stores a comma-separated list. */
export function FilterSelect({
  list,
  name,
  label,
  options,
  multiple = false,
  loading = false,
  width = 180,
}: {
  list: ListController;
  name: string;
  label: string;
  options: readonly FilterOption[];
  multiple?: boolean;
  loading?: boolean;
  width?: number;
}) {
  const raw = list.state.filters[name];
  return (
    <Select<string | string[]>
      aria-label={label}
      placeholder={label}
      allowClear
      showSearch={{ optionFilterProp: 'label' }}
      mode={multiple ? 'multiple' : undefined}
      maxTagCount="responsive"
      loading={loading}
      options={options.map((o) => ({ value: o.value, label: o.label }))}
      value={multiple ? splitFilter(raw) : raw}
      style={{ width }}
      onChange={(value) => {
        const joined = Array.isArray(value) ? value.join(',') : (value as string | undefined);
        list.update({ filters: { [name]: joined ?? '' } });
      }}
    />
  );
}
