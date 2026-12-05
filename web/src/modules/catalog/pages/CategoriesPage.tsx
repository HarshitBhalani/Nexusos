import { PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  App,
  Button,
  Card,
  Flex,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Switch,
  Table,
  Typography,
} from 'antd';
import { useMemo, useState } from 'react';
import { z } from 'zod';
import { Can } from '@/components/access/Can';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { RecordStatus } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError, zodRule } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { toApiError } from '@/services/api';
import { catalogApi, catalogKeys, type Category } from '../api/catalogApi';
import { ArchiveToggle } from '@/components/common/ArchiveToggle';
import { categoryTree, flattenTree, subtreeIds, type CategoryNode } from '../model/categories';

const MASTER = 'products.master.manage';
const MAX_DEPTH = 5;

interface CategoryFormValues {
  name: string;
  parent_id?: string;
  sort_order?: number;
}

interface TreeRow {
  key: string;
  node: CategoryNode;
  children?: TreeRow[];
}

const toRows = (nodes: CategoryNode[]): TreeRow[] =>
  nodes.map((node) => ({
    key: node.category.id,
    node,
    children: node.children.length === 0 ? undefined : toRows(node.children),
  }));

function CategoryModal({
  category,
  parentId,
  tree,
  onClose,
}: {
  category: Category | null;
  parentId: string | undefined;
  tree: CategoryNode[];
  onClose: () => void;
}) {
  const [form] = Form.useForm<CategoryFormValues>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  // A category can't move under itself or its subtree, or deeper than 5 levels.
  const blocked = category === null ? new Set<string>() : subtreeIds(tree, category.id);
  const parents = flattenTree(tree).filter(
    (node) =>
      !blocked.has(node.category.id) &&
      node.depth < MAX_DEPTH - 1 &&
      node.category.archived_at === null,
  );

  const save = useMutation({
    mutationFn: (values: CategoryFormValues) => {
      const input = {
        name: values.name.trim(),
        parent_id: values.parent_id ?? null,
        sort_order: values.sort_order ?? 0,
      };
      return category === null
        ? catalogApi.createCategory(input)
        : catalogApi.updateCategory(category.id, { ...input, version: category.version });
    },
    onSuccess: async () => {
      void message.success(category === null ? 'Category created.' : 'Category saved.');
      await queryClient.invalidateQueries({ queryKey: ['catalog', 'categories'] });
      onClose();
    },
    onError: (error) => {
      if (toApiError(error).code === 'DUPLICATE_NAME') {
        form.setFields([
          { name: 'name', errors: ['A category with this name already exists here.'] },
        ]);
        return;
      }
      applyServerFieldErrors(form, error, ['name', 'parent_id', 'sort_order']);
    },
  });

  return (
    <Modal
      open
      title={category === null ? 'Add category' : `Edit ${category.name}`}
      okText={category === null ? 'Create category' : 'Save'}
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form<CategoryFormValues>
        form={form}
        layout="vertical"
        initialValues={
          category === null
            ? { parent_id: parentId, sort_order: 0 }
            : {
                name: category.name,
                parent_id: category.parent_id ?? undefined,
                sort_order: category.sort_order,
              }
        }
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        <Form.Item
          label="Name"
          name="name"
          required
          rules={[
            zodRule(z.string({ error: 'Enter a name.' }).trim().min(1, 'Enter a name.').max(80)),
          ]}
        >
          <Input maxLength={80} autoFocus />
        </Form.Item>
        <Form.Item label="Parent" name="parent_id" extra="Up to 5 levels.">
          <Select
            allowClear
            placeholder="Top level"
            showSearch={{ optionFilterProp: 'label' }}
            options={parents.map((node) => ({ value: node.category.id, label: node.path }))}
          />
        </Form.Item>
        <Form.Item label="Sort order" name="sort_order" extra="Lower numbers come first.">
          <InputNumber min={-100000} max={100000} precision={0} />
        </Form.Item>
        <FormAlert
          message={
            save.isError &&
            !['DUPLICATE_NAME', 'VALIDATION_FAILED'].includes(toApiError(save.error).code)
              ? describeFormError(save.error)
              : null
          }
        />
      </Form>
    </Modal>
  );
}

type Editing = { category: Category | null; parentId?: string } | null;

export function CategoriesPage() {
  const canManage = usePermission(MASTER);
  const [showArchived, setShowArchived] = useState(false);
  const [editing, setEditing] = useState<Editing>(null);
  const categories = useQuery({
    queryKey: catalogKeys.categories(showArchived),
    queryFn: () => catalogApi.categories(showArchived),
  });
  const tree = useMemo(() => categoryTree(categories.data ?? []), [categories.data]);
  const rows = useMemo(() => toRows(tree), [tree]);

  return (
    <>
      <NxPageHeader
        title="Categories"
        description="Group products for browsing, filters and reports. Filtering by a category includes its subcategories."
        actions={
          <Can permission={MASTER}>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditing({ category: null });
              }}
            >
              Add category
            </Button>
          </Can>
        }
      />
      <Card>
        <Flex align="center" gap={8} style={{ marginBottom: 12 }}>
          <Switch
            checked={showArchived}
            onChange={setShowArchived}
            size="small"
            aria-label="Show archived"
          />
          <Typography.Text>Show archived</Typography.Text>
        </Flex>
        {categories.isError ? (
          <ApiErrorState
            error={categories.error}
            compact
            showNavigation={false}
            onRetry={() => void categories.refetch()}
          />
        ) : (
          <Table<TreeRow>
            loading={categories.isPending}
            dataSource={rows}
            pagination={false}
            expandable={{ defaultExpandAllRows: true }}
            key={rows.length === 0 ? 'empty' : 'loaded'}
            columns={[
              { title: 'Name', key: 'name', render: (_, row) => row.node.category.name },
              {
                title: 'Status',
                key: 'status',
                render: (_, row) => <RecordStatus archivedAt={row.node.category.archived_at} />,
              },
              ...(canManage
                ? [
                    {
                      title: <span className="nx-sr-only">Actions</span>,
                      key: 'actions',
                      render: (_: unknown, row: TreeRow) => {
                        const c = row.node.category;
                        const live = c.archived_at === null;
                        return (
                          <Flex gap={4}>
                            {live && (
                              <Button
                                size="small"
                                aria-label={`Edit ${c.name}`}
                                onClick={() => {
                                  setEditing({ category: c });
                                }}
                              >
                                Edit
                              </Button>
                            )}
                            {live && row.node.depth < MAX_DEPTH - 1 && (
                              <Button
                                size="small"
                                aria-label={`Add a subcategory to ${c.name}`}
                                onClick={() => {
                                  setEditing({ category: null, parentId: c.id });
                                }}
                              >
                                Add subcategory
                              </Button>
                            )}
                            <ArchiveToggle
                              name={c.name}
                              archived={!live}
                              archive={() => catalogApi.archiveCategory(c.id)}
                              restore={() => catalogApi.restoreCategory(c.id)}
                              invalidate={['catalog', 'categories']}
                              confirmText="Archive its subcategories first. Products keep the category until you change it."
                            />
                          </Flex>
                        );
                      },
                    },
                  ]
                : []),
            ]}
          />
        )}
      </Card>
      {editing !== null && (
        <CategoryModal
          category={editing.category}
          parentId={editing.parentId}
          tree={tree}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
    </>
  );
}
