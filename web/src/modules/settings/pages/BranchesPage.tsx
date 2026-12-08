import { PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Button, Card, Col, Form, Input, Modal, Row, Select, Switch, Table, Tag } from 'antd';
import { useState } from 'react';
import { z } from 'zod';
import { Can } from '@/components/access/Can';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError, zodRule } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { toApiError } from '@/services/api';
import {
  branchesQueryKey,
  businessEntitiesQueryKey,
  tenantApi,
  type Branch,
  type BranchInput,
  type BranchStatus,
  type BusinessEntity,
} from '@/services/tenant/tenantApi';
import { AddressFields } from '../components/AddressFields';
import { SettingsPageHeader } from '../components/SettingsPageHeader';
import {
  ADDRESS_FIELD_NAMES,
  formatAddress,
  optionalText,
  toAddressForm,
  toAddressInput,
  type AddressFormValues,
} from '../formValues';

const DEFAULT_TIMEZONE = 'Asia/Kolkata';

/** Rules from BranchInput in the contract. */
const rules = {
  business_entity_id: z
    .string({ error: 'Choose a business entity.' })
    .min(1, 'Choose a business entity.'),
  name: z
    .string({ error: 'Enter a branch name.' })
    .trim()
    .min(2, 'Use at least 2 characters.')
    .max(120, 'Use at most 120 characters.'),
  code: z
    .string({ error: 'Enter a branch code.' })
    .regex(/^[A-Z0-9-]{2,12}$/, 'Use 2–12 capital letters, digits or hyphens.'),
  state_code: z
    .string()
    .regex(/^[0-9]{2}$/, 'Use the 2-digit GST state code, e.g. 27.')
    .optional(),
  phone: z
    .string()
    .regex(/^\+?[0-9]{7,15}$/, 'Enter 7–15 digits, optionally starting with +.')
    .optional(),
};

const FIELDS = [
  'business_entity_id',
  'name',
  'code',
  'state_code',
  'timezone',
  'phone',
  'is_default',
  'status',
  ...ADDRESS_FIELD_NAMES,
];

interface BranchFormValues {
  business_entity_id: string;
  name: string;
  code: string;
  state_code?: string;
  timezone?: string;
  phone?: string;
  is_default?: boolean;
  status?: BranchStatus;
  address?: AddressFormValues;
}

function toInput(values: BranchFormValues): BranchInput {
  return {
    business_entity_id: values.business_entity_id,
    name: values.name.trim(),
    code: values.code.trim(),
    state_code: optionalText(values.state_code),
    timezone: optionalText(values.timezone),
    phone: optionalText(values.phone),
    is_default: values.is_default ?? false,
    address: toAddressInput(values.address),
  };
}

/** Create or edit a branch. Also used by the onboarding wizard. */
export function BranchFormModal({
  branch,
  entities,
  onClose,
  makeDefault = false,
}: {
  branch: Branch | null;
  entities: BusinessEntity[] | undefined;
  onClose: () => void;
  /** Start a new branch as the default (the first branch). */
  makeDefault?: boolean;
}) {
  const [form] = Form.useForm<BranchFormValues>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const editing = branch !== null;

  const save = useMutation({
    mutationFn: (values: BranchFormValues) =>
      branch === null
        ? tenantApi.createBranch(toInput(values))
        : tenantApi.updateBranch(branch.id, {
            ...toInput(values),
            status: values.status,
            version: branch.version,
          }),
    onSuccess: async () => {
      void message.success(editing ? 'Branch updated.' : 'Branch created.');
      await queryClient.invalidateQueries({ queryKey: branchesQueryKey });
      onClose();
    },
    onError: async (error) => {
      if (toApiError(error).code === 'VERSION_CONFLICT') {
        void message.warning(describeFormError(error));
        await queryClient.invalidateQueries({ queryKey: branchesQueryKey });
        onClose();
        return;
      }
      applyServerFieldErrors(form, error, FIELDS);
    },
  });

  const initialValues: Partial<BranchFormValues> =
    branch === null
      ? {
          timezone: DEFAULT_TIMEZONE,
          is_default: makeDefault,
          business_entity_id:
            entities?.find((entity) => entity.is_default)?.id ?? entities?.[0]?.id,
        }
      : {
          business_entity_id: branch.business_entity_id,
          name: branch.name,
          code: branch.code,
          state_code: branch.state_code ?? undefined,
          timezone: branch.timezone,
          phone: branch.phone ?? undefined,
          is_default: branch.is_default,
          status: branch.status,
          address: toAddressForm(branch.address),
        };

  return (
    <Modal
      open
      title={editing ? `Edit ${branch.name}` : 'Add branch'}
      okText={editing ? 'Save changes' : 'Create branch'}
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      width={640}
      destroyOnHidden
    >
      <Form<BranchFormValues>
        form={form}
        layout="vertical"
        requiredMark="optional"
        initialValues={initialValues}
        disabled={save.isPending}
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        <Form.Item
          label="Business entity"
          name="business_entity_id"
          required
          rules={[zodRule(rules.business_entity_id)]}
        >
          <Select
            options={(entities ?? []).map((entity) => ({
              value: entity.id,
              label: entity.legal_name,
            }))}
            placeholder="Choose the legal entity this branch bills under"
          />
        </Form.Item>
        <Row gutter={12}>
          <Col xs={24} sm={16}>
            <Form.Item label="Name" name="name" required rules={[zodRule(rules.name)]}>
              <Input />
            </Form.Item>
          </Col>
          <Col xs={24} sm={8}>
            <Form.Item
              label="Code"
              name="code"
              required
              rules={[zodRule(rules.code)]}
              normalize={(value: string) => value.toUpperCase()}
            >
              <Input className="nx-mono" maxLength={12} />
            </Form.Item>
          </Col>
          <Col xs={24} sm={8}>
            <Form.Item label="GST state code" name="state_code" rules={[zodRule(rules.state_code)]}>
              <Input inputMode="numeric" maxLength={2} />
            </Form.Item>
          </Col>
          <Col xs={24} sm={8}>
            <Form.Item label="Timezone" name="timezone">
              <Input />
            </Form.Item>
          </Col>
          <Col xs={24} sm={8}>
            <Form.Item label="Phone" name="phone" rules={[zodRule(rules.phone)]}>
              <Input type="tel" inputMode="tel" />
            </Form.Item>
          </Col>
          <Col xs={12}>
            <Form.Item label="Default branch" name="is_default" valuePropName="checked">
              <Switch />
            </Form.Item>
          </Col>
          {editing && (
            <Col xs={12}>
              <Form.Item label="Status" name="status">
                <Select
                  options={[
                    { value: 'active', label: 'Active' },
                    { value: 'inactive', label: 'Inactive' },
                  ]}
                />
              </Form.Item>
            </Col>
          )}
        </Row>
        <AddressFields />
        <FormAlert
          message={
            save.isError && toApiError(save.error).code !== 'VERSION_CONFLICT'
              ? describeFormError(save.error)
              : null
          }
        />
      </Form>
    </Modal>
  );
}

type Editing = { branch: Branch | null } | null;

export function BranchesPage() {
  const canManage = usePermission('org.branch.manage');
  const branches = useQuery({ queryKey: branchesQueryKey, queryFn: tenantApi.branches });
  const entities = useQuery({
    queryKey: businessEntitiesQueryKey,
    queryFn: tenantApi.businessEntities,
    // Needed only to choose an entity in the form and to show entity names.
    enabled: canManage,
  });
  const [editing, setEditing] = useState<Editing>(null);
  const entityName = (id: string) =>
    entities.data?.find((entity) => entity.id === id)?.legal_name ?? '—';

  return (
    <>
      <SettingsPageHeader
        title="Branches"
        description="Shops, warehouses and offices. Each branch bills under one business entity."
        actions={
          <Can permission="org.branch.manage">
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditing({ branch: null });
              }}
            >
              Add branch
            </Button>
          </Can>
        }
      />
      <Card>
        {branches.isError ? (
          <ApiErrorState
            error={branches.error}
            compact
            showNavigation={false}
            onRetry={() => {
              void branches.refetch();
            }}
          />
        ) : (
          <Table<Branch>
            rowKey="id"
            loading={branches.isPending}
            dataSource={branches.data}
            pagination={false}
            scroll={{ x: 'max-content' }}
            columns={[
              {
                title: 'Name',
                dataIndex: 'name',
                render: (_value, branch) => (
                  <>
                    {branch.name} {branch.is_default && <Tag>Default</Tag>}
                  </>
                ),
              },
              {
                title: 'Code',
                dataIndex: 'code',
                render: (code: string) => <span className="nx-mono">{code}</span>,
              },
              ...(canManage
                ? [
                    {
                      title: 'Business entity',
                      dataIndex: 'business_entity_id',
                      render: (id: string) => entityName(id),
                    },
                  ]
                : []),
              {
                title: 'State code',
                dataIndex: 'state_code',
                render: (v: string | null) => v ?? '—',
              },
              { title: 'Address', render: (_v, branch) => formatAddress(branch.address) || '—' },
              {
                title: 'Status',
                dataIndex: 'status',
                render: (status: BranchStatus) =>
                  status === 'active' ? <Tag color="green">Active</Tag> : <Tag>Inactive</Tag>,
              },
              ...(canManage
                ? [
                    {
                      title: <span className="nx-sr-only">Actions</span>,
                      key: 'actions',
                      render: (_v: unknown, branch: Branch) => (
                        <Button
                          size="small"
                          aria-label={`Edit ${branch.name}`}
                          onClick={() => {
                            setEditing({ branch });
                          }}
                        >
                          Edit
                        </Button>
                      ),
                    },
                  ]
                : []),
            ]}
          />
        )}
      </Card>
      {editing !== null && (
        <BranchFormModal
          branch={editing.branch}
          entities={entities.data}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
    </>
  );
}
