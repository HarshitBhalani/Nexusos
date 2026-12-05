import { Col, Form, Input, Row, Select } from 'antd';
import { zodRule } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { variantRules } from '../model/variantForm';

const normalizeMoney = (value: string | undefined) =>
  value === undefined ? value : value.replace(/[^\d.]/g, '');

/**
 * Fields of one variant. `path` is the Form.List entry (e.g. [0]) or [] for a stand-alone form.
 */
export function VariantFields({
  path,
  named,
  showStatus = false,
}: {
  path: (string | number)[];
  named: boolean;
  showStatus?: boolean;
}) {
  const canSeeCost = usePermission('products.cost.view');
  return (
    <Row gutter={12}>
      {named && (
        <Col xs={24} md={8}>
          <Form.Item
            label="Variant name"
            name={[...path, 'name']}
            required
            rules={[zodRule(variantRules.name)]}
            extra="E.g. 500 g, Red / M"
          >
            <Input maxLength={120} />
          </Form.Item>
        </Col>
      )}
      <Col xs={24} sm={12} md={named ? 8 : 6}>
        <Form.Item
          label="SKU"
          name={[...path, 'sku']}
          rules={[zodRule(variantRules.sku)]}
          extra="Leave empty to generate one."
          normalize={(value: string) => value.toUpperCase()}
        >
          <Input className="nx-mono" maxLength={40} />
        </Form.Item>
      </Col>
      <Col xs={24} sm={12} md={named ? 8 : 6}>
        <Form.Item
          label="Barcode"
          name={[...path, 'barcode']}
          rules={[zodRule(variantRules.barcode)]}
        >
          <Input className="nx-mono" maxLength={48} />
        </Form.Item>
      </Col>
      <Col xs={12} md={named ? 6 : 4}>
        <Form.Item
          label="Price"
          name={[...path, 'standard_price']}
          required
          rules={[zodRule(variantRules.price)]}
          normalize={normalizeMoney}
        >
          <Input prefix="₹" inputMode="decimal" className="nx-numeric" />
        </Form.Item>
      </Col>
      <Col xs={12} md={named ? 6 : 4}>
        <Form.Item
          label="MRP"
          name={[...path, 'mrp']}
          rules={[zodRule(variantRules.optionalMoney)]}
          normalize={normalizeMoney}
        >
          <Input prefix="₹" inputMode="decimal" className="nx-numeric" />
        </Form.Item>
      </Col>
      {canSeeCost && (
        <Col xs={12} md={named ? 6 : 4}>
          <Form.Item
            label="Cost price"
            name={[...path, 'cost_price']}
            rules={[zodRule(variantRules.optionalMoney)]}
            normalize={normalizeMoney}
          >
            <Input prefix="₹" inputMode="decimal" className="nx-numeric" />
          </Form.Item>
        </Col>
      )}
      {showStatus && (
        <Col xs={12} md={6}>
          <Form.Item label="Status" name={[...path, 'status']}>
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
  );
}
