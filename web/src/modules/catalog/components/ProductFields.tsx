import { Col, Form, Input, Row, Select, Switch } from 'antd';
import { zodRule } from '@/components/forms/formErrors';
import { useCatalogLookups } from '../api/useCatalogLookups';
import { productRules } from '../model/productForm';

/** Product-level fields shared by the create and edit forms. */
export function ProductFields() {
  const lookups = useCatalogLookups();
  const selectProps = { allowClear: true, showSearch: { optionFilterProp: 'label' } } as const;
  return (
    <Row gutter={12}>
      <Col xs={24} md={16}>
        <Form.Item label="Name" name="name" required rules={[zodRule(productRules.name)]}>
          <Input maxLength={200} />
        </Form.Item>
      </Col>
      <Col xs={12} md={4}>
        <Form.Item label="Status" name="status">
          <Select
            options={[
              { value: 'active', label: 'Active' },
              { value: 'inactive', label: 'Inactive' },
            ]}
          />
        </Form.Item>
      </Col>
      <Col xs={12} md={4}>
        <Form.Item label="Track stock" name="track_stock" valuePropName="checked">
          <Switch />
        </Form.Item>
      </Col>
      <Col xs={24}>
        <Form.Item
          label="Description"
          name="description"
          rules={[zodRule(productRules.description)]}
        >
          <Input.TextArea rows={3} maxLength={4000} showCount />
        </Form.Item>
      </Col>
      <Col xs={24} md={12}>
        <Form.Item label="Category" name="category_id">
          <Select
            {...selectProps}
            options={lookups.categoryOptions}
            loading={lookups.categories.isPending}
            placeholder="No category"
          />
        </Form.Item>
      </Col>
      <Col xs={24} md={12}>
        <Form.Item label="Brand" name="brand_id">
          <Select
            {...selectProps}
            options={lookups.brandOptions}
            loading={lookups.brands.isPending}
            placeholder="No brand"
          />
        </Form.Item>
      </Col>
      <Col xs={24} md={12}>
        <Form.Item label="Unit" name="unit_id" required rules={[zodRule(productRules.unit_id)]}>
          <Select
            showSearch={{ optionFilterProp: 'label' }}
            options={lookups.unitOptions}
            loading={lookups.units.isPending}
            placeholder="Choose a unit"
          />
        </Form.Item>
      </Col>
      <Col xs={24} md={12}>
        <Form.Item
          label="Tax class"
          name="tax_class_id"
          extra="Sets the GST rate and HSN/SAC code. Needed before the product can be billed with tax."
        >
          <Select
            {...selectProps}
            options={lookups.taxClassOptions}
            loading={lookups.taxClasses.isPending}
            placeholder="No tax class"
          />
        </Form.Item>
      </Col>
    </Row>
  );
}
