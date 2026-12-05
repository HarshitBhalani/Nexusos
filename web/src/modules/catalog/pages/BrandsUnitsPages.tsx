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
  Switch,
  Table,
  Typography,
  type FormInstance,
} from 'antd';
import { useState } from 'react';
import { z } from 'zod';
import { Can } from '@/components/access/Can';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { RecordStatus } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError, zodRule } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { toApiError } from '@/services/api';
import { catalogApi, catalogKeys, type Brand, type Unit } from '../api/catalogApi';
import { ArchiveToggle } from '@/components/common/ArchiveToggle';

const MASTER = 'products.master.manage';

/** Messages for the conflict codes masters return, shown on the field they concern. */
function conflictField(error: unknown): { field: string; message: string } | null {
  const apiError = toApiError(error);
  if (apiError.code === 'DUPLICATE_NAME') {
    return { field: 'name', message: 'This name is already used.' };
  }
  if (apiError.code === 'DUPLICATE_CODE') {
    return { field: 'code', message: 'This code is already used.' };
  }
  return null;
}

function ShowArchived({ value, onChange }: { value: boolean; onChange: (v: boolean) => void }) {
  return (
    <Flex align="center" gap={8} style={{ marginBottom: 12 }}>
      <Switch checked={value} onChange={onChange} aria-label="Show archived" size="small" />
      <Typography.Text>Show archived</Typography.Text>
    </Flex>
  );
}

// ─────────────────────────────── Brands ───────────────────────────────

function BrandModal({ brand, onClose }: { brand: Brand | null; onClose: () => void }) {
  const [form] = Form.useForm<{ name: string }>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: ({ name }: { name: string }) =>
      brand === null
        ? catalogApi.createBrand({ name: name.trim() })
        : catalogApi.updateBrand(brand.id, { name: name.trim(), version: brand.version }),
    onSuccess: async () => {
      void message.success(brand === null ? 'Brand created.' : 'Brand renamed.');
      await queryClient.invalidateQueries({ queryKey: ['catalog', 'brands'] });
      onClose();
    },
    onError: (error) => {
      const conflict = conflictField(error);
      if (conflict !== null) {
        (form as FormInstance).setFields([{ name: conflict.field, errors: [conflict.message] }]);
        return;
      }
      applyServerFieldErrors(form, error, ['name']);
    },
  });
  return (
    <Modal
      open
      title={brand === null ? 'Add brand' : `Rename ${brand.name}`}
      okText={brand === null ? 'Create brand' : 'Save'}
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form
        form={form}
        layout="vertical"
        initialValues={{ name: brand?.name }}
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
          <Input autoFocus maxLength={80} />
        </Form.Item>
        <FormAlert
          message={
            save.isError &&
            conflictField(save.error) === null &&
            toApiError(save.error).code !== 'VALIDATION_FAILED'
              ? describeFormError(save.error)
              : null
          }
        />
      </Form>
    </Modal>
  );
}

export function BrandsPage() {
  const canManage = usePermission(MASTER);
  const [showArchived, setShowArchived] = useState(false);
  const [editing, setEditing] = useState<{ brand: Brand | null } | null>(null);
  const brands = useQuery({
    queryKey: catalogKeys.brands(showArchived),
    queryFn: () => catalogApi.brands(showArchived),
  });
  return (
    <>
      <NxPageHeader
        title="Brands"
        actions={
          <Can permission={MASTER}>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditing({ brand: null });
              }}
            >
              Add brand
            </Button>
          </Can>
        }
      />
      <Card>
        <ShowArchived value={showArchived} onChange={setShowArchived} />
        {brands.isError ? (
          <ApiErrorState
            error={brands.error}
            compact
            showNavigation={false}
            onRetry={() => void brands.refetch()}
          />
        ) : (
          <Table<Brand>
            rowKey="id"
            loading={brands.isPending}
            dataSource={brands.data}
            pagination={{ pageSize: 50, hideOnSinglePage: true }}
            columns={[
              { title: 'Name', key: 'name', render: (_, b) => b.name },
              {
                title: 'Status',
                key: 'status',
                render: (_, b) => <RecordStatus archivedAt={b.archived_at} />,
              },
              ...(canManage
                ? [
                    {
                      title: <span className="nx-sr-only">Actions</span>,
                      key: 'actions',
                      render: (_: unknown, b: Brand) => (
                        <Flex gap={4}>
                          {b.archived_at === null && (
                            <Button
                              size="small"
                              aria-label={`Rename ${b.name}`}
                              onClick={() => {
                                setEditing({ brand: b });
                              }}
                            >
                              Rename
                            </Button>
                          )}
                          <ArchiveToggle
                            name={b.name}
                            archived={b.archived_at !== null}
                            archive={() => catalogApi.archiveBrand(b.id)}
                            restore={() => catalogApi.restoreBrand(b.id)}
                            invalidate={['catalog', 'brands']}
                          />
                        </Flex>
                      ),
                    },
                  ]
                : []),
            ]}
          />
        )}
      </Card>
      {editing !== null && (
        <BrandModal
          brand={editing.brand}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
    </>
  );
}

// ─────────────────────────────── Units ───────────────────────────────

interface UnitFormValues {
  code: string;
  name: string;
  decimals_allowed: number;
}

const unitRules = {
  code: z
    .string({ error: 'Enter a code.' })
    .regex(/^[A-Za-z][A-Za-z0-9]{0,9}$/, 'Use 1–10 letters or digits, starting with a letter.'),
  name: z.string({ error: 'Enter a name.' }).trim().min(1, 'Enter a name.').max(40),
};

function UnitModal({ unit, onClose }: { unit: Unit | null; onClose: () => void }) {
  const [form] = Form.useForm<UnitFormValues>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (values: UnitFormValues) => {
      const input = {
        code: values.code.trim(),
        name: values.name.trim(),
        decimals_allowed: values.decimals_allowed,
      };
      return unit === null
        ? catalogApi.createUnit(input)
        : catalogApi.updateUnit(unit.id, { ...input, version: unit.version });
    },
    onSuccess: async () => {
      void message.success(unit === null ? 'Unit created.' : 'Unit saved.');
      await queryClient.invalidateQueries({ queryKey: ['catalog', 'units'] });
      onClose();
    },
    onError: (error) => {
      const conflict = conflictField(error);
      if (conflict !== null) {
        (form as FormInstance).setFields([{ name: conflict.field, errors: [conflict.message] }]);
        return;
      }
      applyServerFieldErrors(form, error, ['code', 'name', 'decimals_allowed']);
    },
  });
  return (
    <Modal
      open
      title={unit === null ? 'Add unit' : `Edit ${unit.code}`}
      okText={unit === null ? 'Create unit' : 'Save'}
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form<UnitFormValues>
        form={form}
        layout="vertical"
        initialValues={
          unit === null
            ? { decimals_allowed: 0 }
            : { code: unit.code, name: unit.name, decimals_allowed: unit.decimals_allowed }
        }
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        <Form.Item
          label="Code"
          name="code"
          required
          rules={[zodRule(unitRules.code)]}
          normalize={(v: string) => v.toUpperCase()}
          extra="Short code printed on bills, e.g. PCS, KG, BOX."
        >
          <Input className="nx-mono" maxLength={10} autoFocus />
        </Form.Item>
        <Form.Item label="Name" name="name" required rules={[zodRule(unitRules.name)]}>
          <Input maxLength={40} />
        </Form.Item>
        <Form.Item
          label="Quantity decimals"
          name="decimals_allowed"
          extra="0 for pieces, 3 for kilograms. Can't change once products use the unit."
        >
          <InputNumber min={0} max={4} precision={0} />
        </Form.Item>
        <FormAlert
          message={
            save.isError &&
            conflictField(save.error) === null &&
            toApiError(save.error).code !== 'VALIDATION_FAILED'
              ? describeFormError(save.error)
              : null
          }
        />
      </Form>
    </Modal>
  );
}

export function UnitsPage() {
  const canManage = usePermission(MASTER);
  const [showArchived, setShowArchived] = useState(false);
  const [editing, setEditing] = useState<{ unit: Unit | null } | null>(null);
  const units = useQuery({
    queryKey: catalogKeys.units(showArchived),
    queryFn: () => catalogApi.units(showArchived),
  });
  return (
    <>
      <NxPageHeader
        title="Units"
        description="Units of measure for products."
        actions={
          <Can permission={MASTER}>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditing({ unit: null });
              }}
            >
              Add unit
            </Button>
          </Can>
        }
      />
      <Card>
        <ShowArchived value={showArchived} onChange={setShowArchived} />
        {units.isError ? (
          <ApiErrorState
            error={units.error}
            compact
            showNavigation={false}
            onRetry={() => void units.refetch()}
          />
        ) : (
          <Table<Unit>
            rowKey="id"
            loading={units.isPending}
            dataSource={units.data}
            pagination={{ pageSize: 50, hideOnSinglePage: true }}
            columns={[
              {
                title: 'Code',
                key: 'code',
                render: (_, u) => <span className="nx-mono">{u.code}</span>,
              },
              { title: 'Name', key: 'name', render: (_, u) => u.name },
              {
                title: 'Decimals',
                key: 'decimals',
                align: 'right',
                render: (_, u) => u.decimals_allowed,
              },
              {
                title: 'Status',
                key: 'status',
                render: (_, u) => <RecordStatus archivedAt={u.archived_at} />,
              },
              ...(canManage
                ? [
                    {
                      title: <span className="nx-sr-only">Actions</span>,
                      key: 'actions',
                      render: (_: unknown, u: Unit) => (
                        <Flex gap={4}>
                          {u.archived_at === null && (
                            <Button
                              size="small"
                              aria-label={`Edit ${u.code}`}
                              onClick={() => {
                                setEditing({ unit: u });
                              }}
                            >
                              Edit
                            </Button>
                          )}
                          <ArchiveToggle
                            name={u.code}
                            archived={u.archived_at !== null}
                            archive={() => catalogApi.archiveUnit(u.id)}
                            restore={() => catalogApi.restoreUnit(u.id)}
                            invalidate={['catalog', 'units']}
                          />
                        </Flex>
                      ),
                    },
                  ]
                : []),
            ]}
          />
        )}
      </Card>
      {editing !== null && (
        <UnitModal
          unit={editing.unit}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
    </>
  );
}
