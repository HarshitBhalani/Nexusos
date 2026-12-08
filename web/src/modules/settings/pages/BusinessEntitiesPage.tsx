import { PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Button, Card, Form, Input, Modal, Select, Switch, Table, Tag } from 'antd';
import { useState } from 'react';
import { z } from 'zod';
import { Can } from '@/components/access/Can';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError, zodRule } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { toApiError } from '@/services/api';
import {
  businessEntitiesQueryKey,
  tenantApi,
  type BusinessEntity,
  type BusinessEntityInput,
  type TaxRegime,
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

const TAX_REGIMES: { value: TaxRegime; label: string }[] = [
  { value: 'gst_regular', label: 'GST — regular' },
  { value: 'gst_composition', label: 'GST — composition' },
  { value: 'unregistered', label: 'Not GST registered' },
];

const regimeLabel = (regime: TaxRegime) =>
  TAX_REGIMES.find((option) => option.value === regime)?.label ?? regime;

const legalNameRule = z
  .string({ error: 'Enter the legal name.' })
  .trim()
  .min(2, 'Use at least 2 characters.')
  .max(200, 'Use at most 200 characters.');

/**
 * GSTIN shape: 2-digit state code, PAN (5 letters, 4 digits, 1 letter), entity number, `Z`,
 * check character. The server also verifies the checksum.
 */
const GSTIN_PATTERN = /^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$/;

const FIELDS = ['legal_name', 'tax_regime', 'tax_id', 'is_default', ...ADDRESS_FIELD_NAMES];

interface EntityFormValues {
  legal_name: string;
  tax_regime: TaxRegime;
  tax_id?: string;
  is_default?: boolean;
  address?: AddressFormValues;
}

function toInput(values: EntityFormValues): BusinessEntityInput {
  return {
    legal_name: values.legal_name.trim(),
    tax_regime: values.tax_regime,
    // Unregistered entities have no GSTIN; don't send a stale one.
    tax_id: values.tax_regime === 'unregistered' ? undefined : optionalText(values.tax_id),
    is_default: values.is_default ?? false,
    address: toAddressInput(values.address),
  };
}

/** Create or edit a business entity. Also used by the onboarding wizard. */
export function EntityFormModal({
  entity,
  onClose,
  makeDefault = false,
}: {
  entity: BusinessEntity | null;
  onClose: () => void;
  /** Start a new entity as the default (the first entity). */
  makeDefault?: boolean;
}) {
  const [form] = Form.useForm<EntityFormValues>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const regime = Form.useWatch('tax_regime', form);
  const editing = entity !== null;

  const save = useMutation({
    mutationFn: (values: EntityFormValues) =>
      entity === null
        ? tenantApi.createBusinessEntity(toInput(values))
        : tenantApi.updateBusinessEntity(entity.id, {
            ...toInput(values),
            version: entity.version,
          }),
    onSuccess: async () => {
      void message.success(editing ? 'Business entity updated.' : 'Business entity created.');
      await queryClient.invalidateQueries({ queryKey: businessEntitiesQueryKey });
      onClose();
    },
    onError: async (error) => {
      if (toApiError(error).code === 'VERSION_CONFLICT') {
        void message.warning(describeFormError(error));
        await queryClient.invalidateQueries({ queryKey: businessEntitiesQueryKey });
        onClose();
        return;
      }
      applyServerFieldErrors(form, error, FIELDS);
    },
  });

  const initialValues: Partial<EntityFormValues> =
    entity === null
      ? { tax_regime: 'gst_regular', is_default: makeDefault }
      : {
          legal_name: entity.legal_name,
          tax_regime: entity.tax_regime,
          tax_id: entity.tax_id ?? undefined,
          is_default: entity.is_default,
          address: toAddressForm(entity.address),
        };

  return (
    <Modal
      open
      title={editing ? `Edit ${entity.legal_name}` : 'Add business entity'}
      okText={editing ? 'Save changes' : 'Create entity'}
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      width={640}
      destroyOnHidden
    >
      <Form<EntityFormValues>
        form={form}
        layout="vertical"
        requiredMark="optional"
        initialValues={initialValues}
        disabled={save.isPending}
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        <Form.Item label="Legal name" name="legal_name" required rules={[zodRule(legalNameRule)]}>
          <Input />
        </Form.Item>
        <Form.Item label="Tax registration" name="tax_regime" required>
          <Select options={TAX_REGIMES} />
        </Form.Item>
        {regime !== 'unregistered' && (
          <Form.Item
            label="GSTIN"
            name="tax_id"
            required
            dependencies={['tax_regime']}
            normalize={(value: string) => value.toUpperCase().replace(/\s/g, '')}
            rules={[
              ({ getFieldValue }) => ({
                validator: (_rule, value: unknown) => {
                  if (getFieldValue('tax_regime') === 'unregistered') {
                    return Promise.resolve();
                  }
                  if (typeof value !== 'string' || value === '') {
                    return Promise.reject(
                      new Error('GSTIN is required for GST-registered entities.'),
                    );
                  }
                  return GSTIN_PATTERN.test(value)
                    ? Promise.resolve()
                    : Promise.reject(
                        new Error('Enter a valid 15-character GSTIN, e.g. 27AAPFU0939F1ZV.'),
                      );
                },
              }),
            ]}
          >
            <Input className="nx-mono" maxLength={15} />
          </Form.Item>
        )}
        <Form.Item label="Default entity" name="is_default" valuePropName="checked">
          <Switch />
        </Form.Item>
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

type Editing = { entity: BusinessEntity | null } | null;

export function BusinessEntitiesPage() {
  const canManage = usePermission('org.entity.manage');
  const entities = useQuery({
    queryKey: businessEntitiesQueryKey,
    queryFn: tenantApi.businessEntities,
  });
  const [editing, setEditing] = useState<Editing>(null);

  return (
    <>
      <SettingsPageHeader
        title="Business entities"
        description="The legal registrations your business invoices under, with their GST details."
        actions={
          <Can permission="org.entity.manage">
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditing({ entity: null });
              }}
            >
              Add entity
            </Button>
          </Can>
        }
      />
      <Card>
        {entities.isError ? (
          <ApiErrorState
            error={entities.error}
            compact
            showNavigation={false}
            onRetry={() => {
              void entities.refetch();
            }}
          />
        ) : (
          <Table<BusinessEntity>
            rowKey="id"
            loading={entities.isPending}
            dataSource={entities.data}
            pagination={false}
            scroll={{ x: 'max-content' }}
            columns={[
              {
                title: 'Legal name',
                dataIndex: 'legal_name',
                render: (_value, entity) => (
                  <>
                    {entity.legal_name} {entity.is_default && <Tag>Default</Tag>}
                  </>
                ),
              },
              {
                title: 'Tax registration',
                dataIndex: 'tax_regime',
                render: (regime: TaxRegime) => regimeLabel(regime),
              },
              {
                title: 'GSTIN',
                dataIndex: 'tax_id',
                render: (taxId: string | null) =>
                  taxId === null ? '—' : <span className="nx-mono">{taxId}</span>,
              },
              { title: 'Address', render: (_v, entity) => formatAddress(entity.address) || '—' },
              ...(canManage
                ? [
                    {
                      title: <span className="nx-sr-only">Actions</span>,
                      key: 'actions',
                      render: (_v: unknown, entity: BusinessEntity) => (
                        <Button
                          size="small"
                          aria-label={`Edit ${entity.legal_name}`}
                          onClick={() => {
                            setEditing({ entity });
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
        <EntityFormModal
          entity={editing.entity}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
    </>
  );
}
