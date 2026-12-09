import { PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Checkbox,
  Col,
  Descriptions,
  Flex,
  Form,
  Input,
  Modal,
  Row,
  Skeleton,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useState } from 'react';
import { useNavigate, useParams } from 'react-router';
import { Can } from '@/components/access/Can';
import { NxMoney } from '@/components/common/NxMoney';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { RecordStatus } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { CustomerAccount } from '@/modules/billing';
import { PriceEntries } from '@/modules/pricing';
import { toApiError } from '@/services/api';
import { formatDateTime } from '@/utils/dates';
import {
  customerKeys,
  customersApi,
  GST_REGISTRATION_LABELS,
  type Customer,
  type CustomerAddress,
  type CustomerAddressInput,
  type CustomerContact,
  type CustomerContactInput,
} from '../api/customersApi';
import { ApprovalBadge } from '../components/ApprovalBadge';

function useCustomerCache(customerId: string) {
  const queryClient = useQueryClient();
  return async (customer?: Customer) => {
    if (customer === undefined) {
      await queryClient.invalidateQueries({ queryKey: customerKeys.detail(customerId) });
    } else {
      queryClient.setQueryData(customerKeys.detail(customerId), customer);
    }
    await queryClient.invalidateQueries({ queryKey: customerKeys.lists });
  };
}

const blank = (v: string | undefined) =>
  v === undefined || v.trim() === '' ? undefined : v.trim();

// ─────────────────────────────── Approval ───────────────────────────────

function ReviewModal({
  customer,
  action,
  onClose,
}: {
  customer: Customer;
  action: 'approve' | 'reject';
  onClose: () => void;
}) {
  const [form] = Form.useForm<{ note?: string }>();
  const refresh = useCustomerCache(customer.id);
  const { message } = App.useApp();
  const review = useMutation({
    mutationFn: ({ note }: { note?: string }) =>
      action === 'approve'
        ? customersApi.approve(customer.id, customer.version, blank(note))
        : customersApi.reject(customer.id, customer.version, note?.trim() ?? ''),
    onSuccess: async (updated) => {
      void message.success(action === 'approve' ? 'Customer approved.' : 'Customer rejected.');
      await refresh(updated);
      onClose();
    },
    onError: async (error) => {
      if (toApiError(error).code === 'VERSION_CONFLICT') {
        await refresh();
      }
      applyServerFieldErrors(form, error, ['note']);
    },
  });
  return (
    <Modal
      open
      title={action === 'approve' ? `Approve ${customer.name}?` : `Reject ${customer.name}?`}
      okText={action === 'approve' ? 'Approve' : 'Reject'}
      okButtonProps={{ danger: action === 'reject' }}
      confirmLoading={review.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form
        form={form}
        layout="vertical"
        onFinish={(values) => {
          review.mutate(values);
        }}
      >
        {action === 'approve' && (
          <Descriptions size="small" column={1} style={{ marginBottom: 12 }}>
            <Descriptions.Item label="Credit limit">
              {customer.credit_limit === null ? (
                'No limit'
              ) : (
                <NxMoney value={customer.credit_limit} />
              )}
            </Descriptions.Item>
            <Descriptions.Item label="Credit days">{customer.credit_days ?? '—'}</Descriptions.Item>
            <Descriptions.Item label="Opening balance">
              <NxMoney value={customer.opening_balance} />
            </Descriptions.Item>
          </Descriptions>
        )}
        <Form.Item
          label={action === 'approve' ? 'Note (optional)' : 'Reason'}
          name="note"
          rules={
            action === 'reject'
              ? [
                  {
                    required: true,
                    whitespace: true,
                    message: 'Give a reason so the requester can fix it.',
                  },
                ]
              : []
          }
        >
          <Input.TextArea rows={3} maxLength={500} showCount />
        </Form.Item>
        <FormAlert
          message={
            review.isError && toApiError(review.error).code !== 'VALIDATION_FAILED'
              ? describeFormError(review.error)
              : null
          }
        />
      </Form>
    </Modal>
  );
}

// ─────────────────────────────── Contacts ───────────────────────────────

interface ContactValues {
  name: string;
  designation?: string;
  phone?: string;
  email?: string;
  is_primary?: boolean;
}

function ContactModal({
  customer,
  contact,
  onClose,
}: {
  customer: Customer;
  contact: CustomerContact | null;
  onClose: () => void;
}) {
  const [form] = Form.useForm<ContactValues>();
  const refresh = useCustomerCache(customer.id);
  const save = useMutation({
    mutationFn: (v: ContactValues) => {
      const input: CustomerContactInput = {
        name: v.name.trim(),
        designation: blank(v.designation) ?? '',
        phone: blank(v.phone) ?? null,
        email: blank(v.email) ?? null,
        is_primary: v.is_primary ?? false,
      };
      return contact === null
        ? customersApi.addContact(customer.id, input)
        : customersApi.replaceContact(customer.id, contact.id, input);
    },
    onSuccess: async (updated) => {
      await refresh(updated);
      onClose();
    },
    onError: (error) => {
      applyServerFieldErrors(form, error, ['name', 'designation', 'phone', 'email']);
    },
  });
  return (
    <Modal
      open
      title={contact === null ? 'Add contact' : `Edit ${contact.name}`}
      okText="Save contact"
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form<ContactValues>
        form={form}
        layout="vertical"
        requiredMark="optional"
        initialValues={
          contact === null
            ? { is_primary: customer.contacts.length === 0 }
            : {
                name: contact.name,
                designation: contact.designation,
                phone: contact.phone ?? undefined,
                email: contact.email ?? undefined,
                is_primary: contact.is_primary,
              }
        }
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        <Row gutter={12}>
          <Col xs={24} sm={12}>
            <Form.Item
              label="Name"
              name="name"
              required
              rules={[{ required: true, whitespace: true, message: 'Enter a name.' }]}
            >
              <Input maxLength={120} autoFocus />
            </Form.Item>
          </Col>
          <Col xs={24} sm={12}>
            <Form.Item label="Designation" name="designation">
              <Input maxLength={80} />
            </Form.Item>
          </Col>
          <Col xs={24} sm={12}>
            <Form.Item label="Phone" name="phone">
              <Input type="tel" />
            </Form.Item>
          </Col>
          <Col xs={24} sm={12}>
            <Form.Item label="Email" name="email">
              <Input type="email" />
            </Form.Item>
          </Col>
        </Row>
        {/* The primary flag moves by flagging another contact, not by unflagging this one. */}
        {!(contact?.is_primary ?? false) && (
          <Form.Item name="is_primary" valuePropName="checked">
            <Checkbox>Primary contact</Checkbox>
          </Form.Item>
        )}
        <FormAlert
          message={
            save.isError && toApiError(save.error).code !== 'VALIDATION_FAILED'
              ? describeFormError(save.error)
              : null
          }
        />
      </Form>
    </Modal>
  );
}

// ─────────────────────────────── Addresses ───────────────────────────────

type AddressValues = Omit<CustomerAddressInput, 'state_code'> & { state_code?: string };

function AddressModal({
  customer,
  address,
  onClose,
}: {
  customer: Customer;
  address: CustomerAddress | null;
  onClose: () => void;
}) {
  const [form] = Form.useForm<AddressValues>();
  const refresh = useCustomerCache(customer.id);
  const save = useMutation({
    mutationFn: (v: AddressValues) => {
      const input: CustomerAddressInput = {
        label: blank(v.label) ?? '',
        line1: v.line1.trim(),
        line2: blank(v.line2) ?? '',
        city: blank(v.city) ?? '',
        state: blank(v.state) ?? '',
        state_code: blank(v.state_code) ?? null,
        postal_code: blank(v.postal_code) ?? '',
        country: blank(v.country)?.toUpperCase() ?? 'IN',
        is_default_billing: v.is_default_billing ?? false,
        is_default_shipping: v.is_default_shipping ?? false,
      };
      return address === null
        ? customersApi.addAddress(customer.id, input)
        : customersApi.replaceAddress(customer.id, address.id, input);
    },
    onSuccess: async (updated) => {
      await refresh(updated);
      onClose();
    },
    onError: (error) => {
      applyServerFieldErrors(form, error, [
        'label',
        'line1',
        'line2',
        'city',
        'state',
        'state_code',
        'postal_code',
        'country',
      ]);
    },
  });
  const first = customer.addresses.length === 0;
  return (
    <Modal
      open
      width={640}
      title={address === null ? 'Add address' : 'Edit address'}
      okText="Save address"
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form<AddressValues>
        form={form}
        layout="vertical"
        requiredMark="optional"
        initialValues={
          address === null
            ? { country: 'IN', is_default_billing: first, is_default_shipping: first }
            : { ...address, state_code: address.state_code ?? undefined }
        }
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        <Row gutter={12}>
          <Col xs={24} sm={8}>
            <Form.Item label="Label" name="label">
              <Input maxLength={40} placeholder="Warehouse" />
            </Form.Item>
          </Col>
          <Col xs={24} sm={16}>
            <Form.Item
              label="Address line 1"
              name="line1"
              required
              rules={[{ required: true, whitespace: true, message: 'Enter the address.' }]}
            >
              <Input maxLength={200} />
            </Form.Item>
          </Col>
          <Col xs={24}>
            <Form.Item label="Address line 2" name="line2">
              <Input maxLength={200} />
            </Form.Item>
          </Col>
          <Col xs={12} sm={8}>
            <Form.Item label="City" name="city">
              <Input maxLength={80} />
            </Form.Item>
          </Col>
          <Col xs={12} sm={8}>
            <Form.Item label="State" name="state">
              <Input maxLength={80} />
            </Form.Item>
          </Col>
          <Col xs={12} sm={4}>
            <Form.Item
              label="State code"
              name="state_code"
              rules={[{ pattern: /^[0-9]{2}$/, message: '2 digits, e.g. 27.' }]}
              tooltip="GST state code. Used for place of supply when goods ship here."
            >
              <Input inputMode="numeric" maxLength={2} />
            </Form.Item>
          </Col>
          <Col xs={12} sm={4}>
            <Form.Item label="PIN code" name="postal_code">
              <Input maxLength={12} />
            </Form.Item>
          </Col>
        </Row>
        <Flex gap={16} wrap>
          {!(address?.is_default_billing ?? false) && (
            <Form.Item name="is_default_billing" valuePropName="checked" noStyle>
              <Checkbox>Default billing address</Checkbox>
            </Form.Item>
          )}
          {!(address?.is_default_shipping ?? false) && (
            <Form.Item name="is_default_shipping" valuePropName="checked" noStyle>
              <Checkbox>Default shipping address</Checkbox>
            </Form.Item>
          )}
        </Flex>
        <FormAlert
          message={
            save.isError && toApiError(save.error).code !== 'VALIDATION_FAILED'
              ? describeFormError(save.error)
              : null
          }
        />
      </Form>
    </Modal>
  );
}

const addressText = (a: CustomerAddress) =>
  [a.line1, a.line2, a.city, a.state, a.postal_code].filter((part) => part !== '').join(', ');

// ─────────────────────────────── Page ───────────────────────────────

export function CustomerDetailPage() {
  const { customerId = '' } = useParams();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const { message, modal } = App.useApp();
  const canEdit = usePermission('customers.customer.edit');
  const canSeePrices = usePermission('pricing.price.view');
  const canSeeAccount = usePermission('receivables.ledger.view');
  const refresh = useCustomerCache(customerId);
  const [review, setReview] = useState<'approve' | 'reject' | null>(null);
  const [contact, setContact] = useState<{ contact: CustomerContact | null } | null>(null);
  const [address, setAddress] = useState<{ address: CustomerAddress | null } | null>(null);
  const customer = useQuery({
    queryKey: customerKeys.detail(customerId),
    queryFn: () => customersApi.customer(customerId),
  });

  const archive = useMutation({
    mutationFn: (restore: boolean) =>
      restore ? customersApi.restore(customerId) : customersApi.archive(customerId),
    onSuccess: async (_d, restore) => {
      void message.success(restore ? 'Customer restored.' : 'Customer archived.');
      await refresh();
    },
    onError: (error) => {
      void message.error(describeFormError(error));
    },
  });
  const removeChild = useMutation({
    mutationFn: (target: { kind: 'contact' | 'address'; id: string }) =>
      target.kind === 'contact'
        ? customersApi.deleteContact(customerId, target.id)
        : customersApi.deleteAddress(customerId, target.id),
    onSuccess: (updated) => refresh(updated),
    onError: (error) => {
      void message.error(describeFormError(error));
    },
  });

  if (customer.isPending) {
    return <Skeleton active paragraph={{ rows: 10 }} />;
  }
  if (customer.isError) {
    return <ApiErrorState error={customer.error} onRetry={() => void customer.refetch()} />;
  }
  const c = customer.data;
  const live = c.archived_at === null;
  const editable = canEdit && live;

  return (
    <>
      <NxPageHeader
        title={c.name}
        extra={
          <>
            <ApprovalBadge status={c.approval_status} />
            <RecordStatus status={c.status} archivedAt={c.archived_at} />
          </>
        }
        description={<span className="nx-mono">{c.code}</span>}
        actions={
          <>
            {live && c.approval_status !== 'approved' && (
              <Can permission="customers.customer.approve">
                <Button
                  type="primary"
                  onClick={() => {
                    setReview('approve');
                  }}
                >
                  Approve
                </Button>
                {c.approval_status === 'pending' && (
                  <Button
                    danger
                    onClick={() => {
                      setReview('reject');
                    }}
                  >
                    Reject
                  </Button>
                )}
              </Can>
            )}
            {editable && (
              <Button
                onClick={() => {
                  void navigate(to(`customers/${c.id}/edit`));
                }}
              >
                Edit
              </Button>
            )}
            <Can permission="customers.customer.edit">
              {live ? (
                <Button
                  danger
                  loading={archive.isPending}
                  onClick={() => {
                    modal.confirm({
                      title: `Archive ${c.name}?`,
                      content:
                        'They disappear from lists and selection. You can restore them later.',
                      okText: 'Archive',
                      okButtonProps: { danger: true },
                      onOk: () => archive.mutateAsync(false),
                    });
                  }}
                >
                  Archive
                </Button>
              ) : (
                <Button
                  loading={archive.isPending}
                  onClick={() => {
                    archive.mutate(true);
                  }}
                >
                  Restore
                </Button>
              )}
            </Can>
          </>
        }
      />
      {c.approval_status === 'rejected' && (
        <Alert
          type="error"
          showIcon
          style={{ marginBottom: 16 }}
          title="Rejected"
          description={
            <>
              {c.approval_note === '' ? 'No reason given.' : c.approval_note} Editing the customer
              sends it for approval again.
            </>
          }
        />
      )}
      {c.approval_status === 'pending' && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 16 }}
          title="Waiting for approval. Credit terms and the opening balance are a proposal until approved."
        />
      )}
      <Card title="Overview" style={{ marginBottom: 16 }}>
        <Descriptions column={{ xs: 1, sm: 2, lg: 3 }} size="small">
          <Descriptions.Item label="Type">
            {c.type === 'business' ? 'Business' : 'Retail'}
          </Descriptions.Item>
          <Descriptions.Item label="Legal name">
            {c.legal_name === '' ? '—' : c.legal_name}
          </Descriptions.Item>
          <Descriptions.Item label="GST">
            {GST_REGISTRATION_LABELS[c.gst_registration]}
          </Descriptions.Item>
          <Descriptions.Item label="GSTIN">
            <span className="nx-mono">{c.gstin ?? '—'}</span>
          </Descriptions.Item>
          <Descriptions.Item label="State code">{c.state_code ?? '—'}</Descriptions.Item>
          <Descriptions.Item label="Phone">{c.phone ?? '—'}</Descriptions.Item>
          <Descriptions.Item label="Email">{c.email ?? '—'}</Descriptions.Item>
          <Descriptions.Item label="Group">
            {c.group?.name ?? '—'} {c.is_group_billing_account && <Tag>Billing account</Tag>}
          </Descriptions.Item>
          <Descriptions.Item label="Price group">
            {c.price_group?.name ?? 'Standard prices'}
          </Descriptions.Item>
          <Descriptions.Item label="Credit limit">
            {c.credit_limit === null ? 'No limit' : <NxMoney value={c.credit_limit} />}
          </Descriptions.Item>
          <Descriptions.Item label="Credit days">{c.credit_days ?? '—'}</Descriptions.Item>
          <Descriptions.Item label="Opening balance">
            <NxMoney value={c.opening_balance} />
          </Descriptions.Item>
          <Descriptions.Item label="Created">{formatDateTime(c.created_at)}</Descriptions.Item>
          <Descriptions.Item label="Reviewed">{formatDateTime(c.reviewed_at)}</Descriptions.Item>
          <Descriptions.Item label="Notes">{c.notes === '' ? '—' : c.notes}</Descriptions.Item>
        </Descriptions>
      </Card>
      {canSeeAccount && <CustomerAccount customerId={c.id} customerName={c.name} />}
      <Card
        title="Contacts"
        style={{ marginBottom: 16 }}
        extra={
          editable && (
            <Button
              icon={<PlusOutlined />}
              disabled={c.contacts.length >= 20}
              onClick={() => {
                setContact({ contact: null });
              }}
            >
              Add contact
            </Button>
          )
        }
      >
        <Table<CustomerContact>
          rowKey="id"
          size="small"
          pagination={false}
          dataSource={c.contacts}
          locale={{ emptyText: 'No contacts.' }}
          columns={[
            {
              title: 'Name',
              key: 'name',
              render: (_, x) => (
                <>
                  {x.name} {x.is_primary && <Tag color="blue">Primary</Tag>}
                </>
              ),
            },
            { title: 'Designation', key: 'designation', render: (_, x) => x.designation || '—' },
            { title: 'Phone', key: 'phone', render: (_, x) => x.phone ?? '—' },
            { title: 'Email', key: 'email', render: (_, x) => x.email ?? '—' },
            ...(editable
              ? [
                  {
                    title: <span className="nx-sr-only">Actions</span>,
                    key: 'actions',
                    render: (_: unknown, x: CustomerContact) => (
                      <Flex gap={4}>
                        <Button
                          size="small"
                          aria-label={`Edit contact ${x.name}`}
                          onClick={() => {
                            setContact({ contact: x });
                          }}
                        >
                          Edit
                        </Button>
                        <Button
                          size="small"
                          danger
                          aria-label={`Delete contact ${x.name}`}
                          onClick={() => {
                            modal.confirm({
                              title: `Delete contact ${x.name}?`,
                              okText: 'Delete',
                              okButtonProps: { danger: true },
                              onOk: () => removeChild.mutateAsync({ kind: 'contact', id: x.id }),
                            });
                          }}
                        >
                          Delete
                        </Button>
                      </Flex>
                    ),
                  },
                ]
              : []),
          ]}
        />
      </Card>
      <Card
        title="Addresses"
        extra={
          editable && (
            <Button
              icon={<PlusOutlined />}
              disabled={c.addresses.length >= 20}
              onClick={() => {
                setAddress({ address: null });
              }}
            >
              Add address
            </Button>
          )
        }
      >
        <Table<CustomerAddress>
          rowKey="id"
          size="small"
          pagination={false}
          dataSource={c.addresses}
          locale={{ emptyText: 'No addresses.' }}
          columns={[
            {
              title: 'Address',
              key: 'address',
              render: (_, a) => (
                <>
                  {a.label !== '' && <strong>{a.label}: </strong>}
                  {addressText(a)}
                </>
              ),
            },
            { title: 'State code', key: 'state_code', render: (_, a) => a.state_code ?? '—' },
            {
              title: 'Default for',
              key: 'defaults',
              render: (_, a) => (
                <>
                  {a.is_default_billing && <Tag>Billing</Tag>}
                  {a.is_default_shipping && <Tag>Shipping</Tag>}
                </>
              ),
            },
            ...(editable
              ? [
                  {
                    title: <span className="nx-sr-only">Actions</span>,
                    key: 'actions',
                    render: (_: unknown, a: CustomerAddress) => (
                      <Flex gap={4}>
                        <Button
                          size="small"
                          aria-label={`Edit address ${a.label || a.line1}`}
                          onClick={() => {
                            setAddress({ address: a });
                          }}
                        >
                          Edit
                        </Button>
                        <Button
                          size="small"
                          danger
                          aria-label={`Delete address ${a.label || a.line1}`}
                          onClick={() => {
                            modal.confirm({
                              title: 'Delete this address?',
                              content:
                                'Documents already issued keep their own copy of the address.',
                              okText: 'Delete',
                              okButtonProps: { danger: true },
                              onOk: () => removeChild.mutateAsync({ kind: 'address', id: a.id }),
                            });
                          }}
                        >
                          Delete
                        </Button>
                      </Flex>
                    ),
                  },
                ]
              : []),
          ]}
        />
      </Card>
      {canSeePrices && (
        <Card
          title="Special prices"
          style={{ marginBottom: 16 }}
          extra={
            <Typography.Text type="secondary">
              {c.price_group === null
                ? 'Beat price lists and the standard price.'
                : `Beat ${c.price_group.name} prices and price lists.`}
            </Typography.Text>
          }
        >
          <PriceEntries owner={{ kind: 'customer', id: c.id, name: c.name, archived: !live }} />
        </Card>
      )}
      {review !== null && (
        <ReviewModal
          customer={c}
          action={review}
          onClose={() => {
            setReview(null);
          }}
        />
      )}
      {contact !== null && (
        <ContactModal
          customer={c}
          contact={contact.contact}
          onClose={() => {
            setContact(null);
          }}
        />
      )}
      {address !== null && (
        <AddressModal
          customer={c}
          address={address.address}
          onClose={() => {
            setAddress(null);
          }}
        />
      )}
    </>
  );
}
