import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Col,
  Flex,
  Form,
  Input,
  Row,
  Skeleton,
  Typography,
  type FormInstance,
} from 'antd';
import { useNavigate, useParams } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { toApiError } from '@/services/api';
import {
  customerKeys,
  customersApi,
  type Customer,
  type CustomerAddressInput,
  type CustomerContactInput,
} from '../api/customersApi';
import { CustomerFormFields } from '../components/CustomerForm';
import {
  changedFields,
  CUSTOMER_FIELD_NAMES,
  customerFormValues,
  toCustomerFields,
  type CustomerFormValues,
} from '../model/customerForm';

interface CreateValues extends CustomerFormValues {
  contact?: { name?: string; designation?: string; phone?: string; email?: string };
  address?: {
    label?: string;
    line1?: string;
    line2?: string;
    city?: string;
    state?: string;
    postal_code?: string;
  };
}

const blank = (v: string | undefined) =>
  v === undefined || v.trim() === '' ? undefined : v.trim();

function firstContact(values: CreateValues): CustomerContactInput[] | undefined {
  const name = blank(values.contact?.name);
  if (name === undefined) {
    return undefined;
  }
  return [
    {
      name,
      designation: blank(values.contact?.designation),
      phone: blank(values.contact?.phone) ?? null,
      email: blank(values.contact?.email) ?? null,
    },
  ];
}

function firstAddress(values: CreateValues): CustomerAddressInput[] | undefined {
  const line1 = blank(values.address?.line1);
  if (line1 === undefined) {
    return undefined;
  }
  const a = values.address;
  return [
    {
      label: blank(a?.label),
      line1,
      line2: blank(a?.line2),
      city: blank(a?.city),
      state: blank(a?.state),
      postal_code: blank(a?.postal_code),
    },
  ];
}

/** Server paths `contacts[0].x` / `addresses[0].x` → the single contact/address fields here. */
function applyCreateErrors(form: ReturnType<typeof Form.useForm<CreateValues>>[0], error: unknown) {
  applyServerFieldErrors(form, error, CUSTOMER_FIELD_NAMES);
  const fields = toApiError(error).details?.fields;
  if (typeof fields !== 'object' || fields === null) {
    return;
  }
  const nested: { name: string[]; errors: string[] }[] = [];
  for (const [key, message] of Object.entries(fields as Record<string, unknown>)) {
    const match = /^(contacts|addresses)\[0\]\.(\w+)$/.exec(key);
    if (match !== null && typeof message === 'string') {
      nested.push({
        name: [match[1] === 'contacts' ? 'contact' : 'address', match[2] ?? ''],
        errors: [message],
      });
    }
  }
  (form as FormInstance).setFields(nested);
}

function CreateCustomer() {
  const [form] = Form.useForm<CreateValues>();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const canApprove = usePermission('customers.customer.approve');

  const create = useMutation({
    mutationFn: (values: CreateValues) =>
      customersApi.create({
        ...toCustomerFields(values),
        code: blank(values.code),
        contacts: firstContact(values),
        addresses: firstAddress(values),
      }),
    onSuccess: async (customer) => {
      void message.success(
        customer.approval_status === 'pending'
          ? 'Customer created and sent for approval.'
          : 'Customer created.',
      );
      await queryClient.invalidateQueries({ queryKey: customerKeys.lists });
      void navigate(to(`customers/${customer.id}`), { replace: true });
    },
    onError: (error) => {
      if (toApiError(error).code === 'DUPLICATE_CODE') {
        form.setFields([{ name: 'code', errors: ['This code is already used.'] }]);
        return;
      }
      applyCreateErrors(form, error);
    },
  });

  return (
    <>
      <NxPageHeader title="New customer" />
      {!canApprove && (
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 16 }}
          title="New customers you add start as pending until someone who approves customers reviews them. Credit terms you enter are a proposal."
        />
      )}
      <Form<CreateValues>
        form={form}
        layout="vertical"
        requiredMark="optional"
        disabled={create.isPending}
        initialValues={{
          type: 'retail',
          gst_registration: 'unregistered',
          status: 'active',
          opening_balance: '0',
        }}
        onFinish={(values) => {
          create.mutate(values);
        }}
      >
        <Card style={{ marginBottom: 16 }}>
          <CustomerFormFields form={form} creating creditLocked={false} />
        </Card>
        <Card title="Primary contact (optional)" style={{ marginBottom: 16 }}>
          <Row gutter={12}>
            <Col xs={24} md={6}>
              <Form.Item label="Name" name={['contact', 'name']}>
                <Input maxLength={120} />
              </Form.Item>
            </Col>
            <Col xs={24} md={6}>
              <Form.Item label="Designation" name={['contact', 'designation']}>
                <Input maxLength={80} />
              </Form.Item>
            </Col>
            <Col xs={24} md={6}>
              <Form.Item label="Phone" name={['contact', 'phone']}>
                <Input type="tel" />
              </Form.Item>
            </Col>
            <Col xs={24} md={6}>
              <Form.Item label="Email" name={['contact', 'email']}>
                <Input type="email" />
              </Form.Item>
            </Col>
          </Row>
        </Card>
        <Card title="Address (optional)" style={{ marginBottom: 16 }}>
          <Typography.Paragraph type="secondary">
            Becomes the default billing and shipping address. Add more after saving.
          </Typography.Paragraph>
          <Row gutter={12}>
            <Col xs={24} md={6}>
              <Form.Item label="Label" name={['address', 'label']}>
                <Input maxLength={40} placeholder="Head office" />
              </Form.Item>
            </Col>
            <Col xs={24} md={18}>
              <Form.Item label="Address line 1" name={['address', 'line1']}>
                <Input maxLength={200} />
              </Form.Item>
            </Col>
            <Col xs={24} md={12}>
              <Form.Item label="Address line 2" name={['address', 'line2']}>
                <Input maxLength={200} />
              </Form.Item>
            </Col>
            <Col xs={12} md={4}>
              <Form.Item label="City" name={['address', 'city']}>
                <Input maxLength={80} />
              </Form.Item>
            </Col>
            <Col xs={12} md={4}>
              <Form.Item label="State" name={['address', 'state']}>
                <Input maxLength={80} />
              </Form.Item>
            </Col>
            <Col xs={12} md={4}>
              <Form.Item label="PIN code" name={['address', 'postal_code']}>
                <Input maxLength={12} inputMode="numeric" />
              </Form.Item>
            </Col>
          </Row>
        </Card>
        <FormAlert
          message={
            create.isError &&
            !['VALIDATION_FAILED', 'DUPLICATE_CODE'].includes(toApiError(create.error).code)
              ? describeFormError(create.error)
              : null
          }
        />
        <Flex gap={8} justify="flex-end">
          <Button
            onClick={() => {
              void navigate(to('customers'));
            }}
          >
            Cancel
          </Button>
          <Button type="primary" htmlType="submit" loading={create.isPending}>
            Create customer
          </Button>
        </Flex>
      </Form>
    </>
  );
}

function EditCustomer({ customer }: { customer: Customer }) {
  const [form] = Form.useForm<CustomerFormValues>();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const canApprove = usePermission('customers.customer.approve');
  const initial = customerFormValues(customer);
  const back = () => {
    void navigate(to(`customers/${customer.id}`));
  };

  const save = useMutation({
    mutationFn: (values: CustomerFormValues) =>
      customersApi.update(customer.id, {
        ...changedFields(toCustomerFields(initial), toCustomerFields(values)),
        version: customer.version,
      }),
    onSuccess: async (updated) => {
      void message.success(
        customer.approval_status === 'rejected' && updated.approval_status === 'pending'
          ? 'Customer saved and sent for approval again.'
          : 'Customer saved.',
      );
      queryClient.setQueryData(customerKeys.detail(customer.id), updated);
      await queryClient.invalidateQueries({ queryKey: customerKeys.lists });
      back();
    },
    onError: async (error) => {
      const code = toApiError(error).code;
      if (code === 'VERSION_CONFLICT') {
        void message.warning(describeFormError(error));
        await queryClient.invalidateQueries({ queryKey: customerKeys.detail(customer.id) });
        return;
      }
      applyServerFieldErrors(form, error, CUSTOMER_FIELD_NAMES);
    },
  });

  return (
    <>
      <NxPageHeader
        title={`Edit ${customer.name}`}
        description={<span className="nx-mono">{customer.code}</span>}
      />
      {customer.approval_status === 'rejected' && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 16 }}
          title="This customer was rejected. Saving changes sends it for approval again."
          description={
            customer.approval_note === '' ? undefined : `Reason: ${customer.approval_note}`
          }
        />
      )}
      <Form<CustomerFormValues>
        key={customer.version}
        form={form}
        layout="vertical"
        requiredMark="optional"
        disabled={save.isPending}
        initialValues={initial}
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        <Card style={{ marginBottom: 16 }}>
          <CustomerFormFields
            form={form}
            creating={false}
            creditLocked={customer.approval_status === 'approved' && !canApprove}
          />
        </Card>
        <FormAlert
          message={
            save.isError &&
            !['VALIDATION_FAILED', 'VERSION_CONFLICT'].includes(toApiError(save.error).code)
              ? describeFormError(save.error)
              : null
          }
        />
        <Flex gap={8} justify="flex-end">
          <Button onClick={back}>Cancel</Button>
          <Button type="primary" htmlType="submit" loading={save.isPending}>
            Save changes
          </Button>
        </Flex>
      </Form>
    </>
  );
}

export function CustomerCreatePage() {
  return <CreateCustomer />;
}

export function CustomerEditPage() {
  const { customerId = '' } = useParams();
  const customer = useQuery({
    queryKey: customerKeys.detail(customerId),
    queryFn: () => customersApi.customer(customerId),
  });
  if (customer.isPending) {
    return <Skeleton active paragraph={{ rows: 10 }} />;
  }
  if (customer.isError) {
    return <ApiErrorState error={customer.error} onRetry={() => void customer.refetch()} />;
  }
  return <EditCustomer customer={customer.data} />;
}
