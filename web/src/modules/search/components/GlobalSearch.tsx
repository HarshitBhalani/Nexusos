import { CloseOutlined, HistoryOutlined, SearchOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Empty, Flex, Input, Modal, Space, Spin, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import {
  SEARCH_TYPES,
  SEARCH_TYPE_LABELS,
  searchApi,
  searchKeys,
  type SearchHit,
  type SearchType,
} from '../api/searchApi';

function stripLeadingSlash(path: string): string {
  return path.replace(/^\/+/, '');
}

export function GlobalSearchTrigger() {
  const to = useWorkspacePath();
  const navigate = useNavigate();
  const queryClient = useQueryClient();

  const [open, setOpen] = useState(false);
  const [text, setText] = useState('');
  const [debounced, setDebounced] = useState('');
  const [selectedType, setSelectedType] = useState<SearchType | 'all'>('all');
  const [activeIndex, setActiveIndex] = useState(0);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setOpen((prev) => !prev);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('keydown', onKeyDown);
    };
  }, []);

  useEffect(() => {
    const id = setTimeout(() => {
      setDebounced(text.trim());
      setActiveIndex(0);
    }, 180);
    return () => {
      clearTimeout(id);
    };
  }, [text]);

  const typeParam = selectedType === 'all' ? '' : selectedType;

  const recent = useQuery({
    queryKey: searchKeys.recent,
    queryFn: searchApi.recent,
    enabled: open && debounced === '',
    retry: false,
  });

  const results = useQuery({
    queryKey: searchKeys.search(debounced, typeParam),
    queryFn: () => searchApi.search(debounced, typeParam),
    enabled: open && debounced !== '',
    retry: false,
  });

  const saveRecent = useMutation({
    mutationFn: (hit: SearchHit) =>
      searchApi.addRecent({
        query: debounced !== '' ? debounced : hit.title,
        types: typeParam === '' ? [] : [typeParam],
        entity_type: hit.type,
        entity_id: hit.id,
        label: hit.title,
        link: hit.link,
      }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: searchKeys.recent });
    },
  });

  const deleteRecent = useMutation({
    mutationFn: (id: string) => searchApi.deleteRecent(id),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: searchKeys.recent });
    },
  });

  const clearRecent = useMutation({
    mutationFn: () => searchApi.clearRecent(),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: searchKeys.recent });
    },
  });

  const hits = results.data?.hits ?? [];

  const openHit = (hit: SearchHit) => {
    saveRecent.mutate(hit);
    setOpen(false);
    setText('');
    setDebounced('');
    void navigate(to(stripLeadingSlash(hit.link)));
  };

  const handleInputKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (hits.length === 0) {
      return;
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setActiveIndex((prev) => (prev + 1) % hits.length);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActiveIndex((prev) => (prev - 1 + hits.length) % hits.length);
    } else if (e.key === 'Enter') {
      const target = hits[activeIndex] ?? hits[0];
      if (target !== undefined) {
        e.preventDefault();
        openHit(target);
      }
    }
  };

  return (
    <>
      <Button
        icon={<SearchOutlined />}
        aria-label="Global search"
        onClick={() => {
          setOpen(true);
        }}
      >
        <span>Search</span>
        <Tag style={{ marginInlineStart: 6, marginInlineEnd: 0, fontSize: 11 }}>Ctrl+K</Tag>
      </Button>

      <Modal
        open={open}
        title="Search NexusOS"
        footer={null}
        width={680}
        onCancel={() => {
          setOpen(false);
        }}
        destroyOnHidden
      >
        <Space orientation="vertical" size={12} style={{ width: '100%' }}>
          <Input
            autoFocus
            allowClear
            prefix={<SearchOutlined />}
            aria-label="Global search query"
            placeholder="Search customers, products, SKU, orders, invoices, payments…"
            value={text}
            onChange={(e) => {
              setText(e.target.value);
            }}
            onKeyDown={handleInputKeyDown}
          />

          <Flex wrap gap={6}>
            <Tag.CheckableTag
              checked={selectedType === 'all'}
              onChange={() => {
                setSelectedType('all');
              }}
            >
              All
            </Tag.CheckableTag>
            {SEARCH_TYPES.map((t) => (
              <Tag.CheckableTag
                key={t}
                checked={selectedType === t}
                onChange={() => {
                  setSelectedType(selectedType === t ? 'all' : t);
                }}
              >
                {SEARCH_TYPE_LABELS[t]}
              </Tag.CheckableTag>
            ))}
          </Flex>

          {debounced === '' ? (
            <div>
              <Flex justify="space-between" align="center" style={{ marginBottom: 8 }}>
                <Typography.Text type="secondary">Recent searches</Typography.Text>
                {(recent.data?.length ?? 0) > 0 && (
                  <Button
                    size="small"
                    type="link"
                    loading={clearRecent.isPending}
                    onClick={() => {
                      clearRecent.mutate();
                    }}
                  >
                    Clear history
                  </Button>
                )}
              </Flex>
              {recent.isPending ? (
                <Spin size="small" />
              ) : (recent.data?.length ?? 0) === 0 ? (
                <Empty
                  image={Empty.PRESENTED_IMAGE_SIMPLE}
                  description="Type to search records across your workspace."
                />
              ) : (
                <Space orientation="vertical" size={6} style={{ width: '100%' }}>
                  {(recent.data ?? []).map((r) => (
                    <Flex
                      key={r.id}
                      justify="space-between"
                      align="center"
                      style={{
                        padding: '6px 10px',
                        borderRadius: 6,
                        border: '1px solid rgba(140, 140, 140, 0.2)',
                      }}
                    >
                      <Button
                        type="text"
                        icon={<HistoryOutlined />}
                        style={{ flex: 1, textAlign: 'left', justifyContent: 'flex-start' }}
                        onClick={() => {
                          if (r.link !== undefined && r.link !== '') {
                            setOpen(false);
                            void navigate(to(stripLeadingSlash(r.link)));
                          } else {
                            setText(r.query);
                            setDebounced(r.query);
                          }
                        }}
                      >
                        <span>{r.label !== undefined && r.label !== '' ? r.label : r.query}</span>
                      </Button>
                      <Button
                        size="small"
                        type="text"
                        aria-label={`Remove ${r.query}`}
                        icon={<CloseOutlined />}
                        onClick={() => {
                          deleteRecent.mutate(r.id);
                        }}
                      />
                    </Flex>
                  ))}
                </Space>
              )}
            </div>
          ) : results.isFetching && hits.length === 0 ? (
            <Flex justify="center" style={{ padding: 24 }}>
              <Spin />
            </Flex>
          ) : hits.length === 0 ? (
            <Empty description={`No matches for "${debounced}".`} />
          ) : (
            <Space
              orientation="vertical"
              size={6}
              style={{ width: '100%', maxHeight: 380, overflowY: 'auto' }}
            >
              {hits.map((hit, idx) => (
                <div
                  key={`${hit.type}-${hit.id}`}
                  role="button"
                  tabIndex={0}
                  onClick={() => {
                    openHit(hit);
                  }}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault();
                      openHit(hit);
                    }
                  }}
                  style={{
                    padding: '8px 10px',
                    borderRadius: 6,
                    cursor: 'pointer',
                    border:
                      idx === activeIndex
                        ? '1px solid #1677ff'
                        : '1px solid rgba(140, 140, 140, 0.2)',
                    background: idx === activeIndex ? 'rgba(22, 119, 255, 0.06)' : undefined,
                  }}
                >
                  <Flex justify="space-between" align="center" gap={8}>
                    <div>
                      <Space size={8}>
                        <Tag color="blue">{SEARCH_TYPE_LABELS[hit.type]}</Tag>
                        <Typography.Text strong>{hit.title}</Typography.Text>
                      </Space>
                      {hit.subtitle !== '' && (
                        <div>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                            {hit.subtitle}
                          </Typography.Text>
                        </div>
                      )}
                    </div>
                    {hit.status !== undefined && hit.status !== '' && <Tag>{hit.status}</Tag>}
                  </Flex>
                </div>
              ))}
            </Space>
          )}
        </Space>
      </Modal>
    </>
  );
}
