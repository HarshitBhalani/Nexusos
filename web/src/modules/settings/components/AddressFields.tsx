import { Col, Form, Input, Row } from 'antd';
import { z } from 'zod';
import { zodRule } from '@/components/forms/formErrors';

const max = (length: number) =>
  zodRule(
    z
      .string()
      .max(length, `Use at most ${String(length)} characters.`)
      .optional(),
  );

/** Address inputs named `address.*`, matching the contract's Address schema. */
export function AddressFields() {
  return (
    <fieldset style={{ border: 'none', margin: 0, padding: 0 }}>
      <legend style={{ fontWeight: 600, marginBottom: 8, fontSize: 'inherit' }}>Address</legend>
      <Form.Item label="Line 1" name={['address', 'line1']} rules={[max(200)]}>
        <Input autoComplete="address-line1" />
      </Form.Item>
      <Form.Item label="Line 2" name={['address', 'line2']} rules={[max(200)]}>
        <Input autoComplete="address-line2" />
      </Form.Item>
      <Row gutter={12}>
        <Col xs={24} sm={12}>
          <Form.Item label="City" name={['address', 'city']} rules={[max(80)]}>
            <Input autoComplete="address-level2" />
          </Form.Item>
        </Col>
        <Col xs={24} sm={12}>
          <Form.Item label="State" name={['address', 'state']} rules={[max(80)]}>
            <Input autoComplete="address-level1" />
          </Form.Item>
        </Col>
        <Col xs={24} sm={12}>
          <Form.Item label="Postal code" name={['address', 'postal_code']} rules={[max(12)]}>
            <Input autoComplete="postal-code" />
          </Form.Item>
        </Col>
        <Col xs={24} sm={12}>
          <Form.Item
            label="Country"
            name={['address', 'country']}
            normalize={(value: string) => value.toUpperCase()}
            rules={[
              zodRule(
                z
                  .string()
                  .regex(/^[A-Z]{2}$/, 'Use a 2-letter country code, e.g. IN.')
                  .optional(),
              ),
            ]}
          >
            <Input maxLength={2} autoComplete="country" />
          </Form.Item>
        </Col>
      </Row>
    </fieldset>
  );
}
