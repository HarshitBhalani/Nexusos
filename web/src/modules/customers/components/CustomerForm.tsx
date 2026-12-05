import { Col, Form, Input, InputNumber, Row, Select, Typography, type FormInstance } from 'antd';
import { useQuery } from '@tanstack/react-query';
import { zodRule } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import {
  customerKeys,
  customersApi,
  GST_REGISTRATION_LABELS,
  type GstRegistration,
} from '../api/customersApi';
import { gstinStateCode } from '../model/gstin';
import { customerRules, type CustomerFormValues } from '../model/customerForm';

const money = (value: string | undefined) =>
  value === undefined ? value : value.replace(/[^\d.]/g, '');

/** The customer's own fields. Contacts and addresses are edited separately. */
export function CustomerFormFields({
  form,
  creating,
  creditLocked,
}: {
  form: FormInstance<CustomerFormValues>;
  creating: boolean;
  /** Approved customer and the user can't approve: credit terms are read-only. */
  creditLocked: boolean;
}) {
  const registration = Form.useWatch('gst_registration', form) as GstRegistration | undefined;
  const gstin: string | undefined = Form.useWatch('gstin', form);
  const registered = registration !== undefined && registration !== 'unregistered';
  const canSeePrices = usePermission('pricing.price.view');
  const groups = useQuery({
    queryKey: customerKeys.groups(),
    queryFn: () => customersApi.groups(),
    staleTime: 60_000,
  });
  const priceGroups = useQuery({
    queryKey: customerKeys.priceGroups,
    queryFn: customersApi.priceGroups,
    enabled: canSeePrices,
    staleTime: 60_000,
  });
  const derivedState = gstin === undefined ? null : gstinStateCode(gstin.trim().toUpperCase());

  return (
    <>
      <Typography.Title level={5}>Identity</Typography.Title>
      <Row gutter={12}>
        {creating && (
          <Col xs={24} sm={8} md={6}>
            <Form.Item
              label="Code"
              name="code"
              rules={[zodRule(customerRules.code)]}
              normalize={(v: string) => v.toUpperCase()}
              extra="Leave empty to generate (C00001…)."
            >
              <Input className="nx-mono" maxLength={20} />
            </Form.Item>
          </Col>
        )}
        <Col xs={24} sm={creating ? 16 : 12} md={creating ? 10 : 12}>
          <Form.Item label="Name" name="name" required rules={[zodRule(customerRules.name)]}>
            <Input maxLength={200} />
          </Form.Item>
        </Col>
        <Col xs={24} sm={12} md={8}>
          <Form.Item label="Legal name" name="legal_name" extra="If different, e.g. for invoices.">
            <Input maxLength={200} />
          </Form.Item>
        </Col>
        <Col xs={12} md={6}>
          <Form.Item label="Type" name="type">
            <Select
              options={[
                { value: 'retail', label: 'Retail' },
                { value: 'business', label: 'Business' },
              ]}
            />
          </Form.Item>
        </Col>
        {!creating && (
          <Col xs={12} md={6}>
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
        <Col xs={24} sm={12} md={6}>
          <Form.Item label="Phone" name="phone" rules={[zodRule(customerRules.phone)]}>
            <Input type="tel" inputMode="tel" />
          </Form.Item>
        </Col>
        <Col xs={24} sm={12} md={6}>
          <Form.Item label="Email" name="email" rules={[zodRule(customerRules.email)]}>
            <Input type="email" />
          </Form.Item>
        </Col>
      </Row>

      <Typography.Title level={5}>GST</Typography.Title>
      <Row gutter={12}>
        <Col xs={24} sm={12} md={8}>
          <Form.Item label="Registration" name="gst_registration">
            <Select
              options={Object.entries(GST_REGISTRATION_LABELS).map(([value, label]) => ({
                value,
                label,
              }))}
            />
          </Form.Item>
        </Col>
        {registered ? (
          <Col xs={24} sm={12} md={8}>
            <Form.Item
              label="GSTIN"
              name="gstin"
              required
              rules={[
                { required: true, whitespace: true, message: 'Enter the GSTIN.' },
                zodRule(customerRules.gstin),
              ]}
              normalize={(v: string) => v.toUpperCase().replace(/\s/g, '')}
              extra={
                derivedState === null ? undefined : `State code ${derivedState} (from the GSTIN).`
              }
            >
              <Input className="nx-mono" maxLength={15} />
            </Form.Item>
          </Col>
        ) : (
          <Col xs={24} sm={12} md={8}>
            <Form.Item
              label="State code"
              name="state_code"
              rules={[zodRule(customerRules.stateCode)]}
              extra="Decides place of supply for walk-in style billing."
            >
              <Input inputMode="numeric" maxLength={2} />
            </Form.Item>
          </Col>
        )}
      </Row>

      <Typography.Title level={5}>Grouping and credit</Typography.Title>
      {creditLocked && (
        <Typography.Paragraph type="secondary">
          Credit terms and the opening balance of an approved customer can only be changed by
          someone who approves customers.
        </Typography.Paragraph>
      )}
      <Row gutter={12}>
        <Col xs={24} sm={12} md={8}>
          <Form.Item label="Group" name="group_id" extra="Outlets of one business billed together.">
            <Select
              allowClear
              placeholder="No group"
              loading={groups.isPending}
              showSearch={{ optionFilterProp: 'label' }}
              options={(groups.data ?? []).map((g) => ({ value: g.id, label: g.name }))}
            />
          </Form.Item>
        </Col>
        {canSeePrices && (
          <Col xs={24} sm={12} md={8}>
            <Form.Item label="Price group" name="price_group_id">
              <Select
                allowClear
                placeholder="Standard prices"
                loading={priceGroups.isPending}
                showSearch={{ optionFilterProp: 'label' }}
                options={(priceGroups.data ?? [])
                  .filter((g) => g.archived_at === null)
                  .map((g) => ({ value: g.id, label: g.name }))}
              />
            </Form.Item>
          </Col>
        )}
      </Row>
      <Row gutter={12}>
        <Col xs={12} md={6}>
          <Form.Item
            label="Credit limit"
            name="credit_limit"
            rules={[zodRule(customerRules.money)]}
            normalize={money}
            extra="Empty means no limit."
          >
            <Input prefix="₹" inputMode="decimal" className="nx-numeric" disabled={creditLocked} />
          </Form.Item>
        </Col>
        <Col xs={12} md={6}>
          <Form.Item label="Credit days" name="credit_days">
            <InputNumber
              min={0}
              max={365}
              precision={0}
              style={{ width: '100%' }}
              disabled={creditLocked}
            />
          </Form.Item>
        </Col>
        <Col xs={24} md={6}>
          <Form.Item
            label="Opening balance"
            name="opening_balance"
            rules={[zodRule(customerRules.openingBalance)]}
            extra="Owed by the customer; negative for an advance."
          >
            <Input prefix="₹" inputMode="decimal" className="nx-numeric" disabled={creditLocked} />
          </Form.Item>
        </Col>
      </Row>
      <Form.Item label="Notes" name="notes" rules={[zodRule(customerRules.notes)]}>
        <Input.TextArea rows={3} maxLength={2000} showCount />
      </Form.Item>
    </>
  );
}
