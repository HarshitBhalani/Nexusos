import { DeleteOutlined, PlusOutlined } from '@ant-design/icons';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { App, Button, Card, Flex, Form, Switch, Typography } from 'antd';
import { useNavigate } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { toApiError } from '@/services/api';
import { catalogApi, catalogKeys } from '../api/catalogApi';
import { ProductFields } from '../components/ProductFields';
import { VariantFields } from '../components/VariantFields';
import { PRODUCT_FIELD_NAMES, toProductFields, type ProductFormValues } from '../model/productForm';
import { toVariantInput, VARIANT_FIELD_NAMES, type VariantFormValues } from '../model/variantForm';

const MAX_VARIANTS = 100;

interface CreateFormValues extends ProductFormValues {
  variants: VariantFormValues[];
}

const FIELDS = [...PRODUCT_FIELD_NAMES, ...VARIANT_FIELD_NAMES.map((f) => `variants[].${f}`)];

/** A conflict on a code names the code; point at the variant that used it. */
function markDuplicate(
  form: ReturnType<typeof Form.useForm<CreateFormValues>>[0],
  error: unknown,
): boolean {
  const apiError = toApiError(error);
  const field =
    apiError.code === 'DUPLICATE_SKU'
      ? 'sku'
      : apiError.code === 'DUPLICATE_BARCODE'
        ? 'barcode'
        : null;
  const code = field === null ? undefined : apiError.details?.[field];
  if (field === null || typeof code !== 'string') {
    return false;
  }
  const variants = form.getFieldValue('variants') as VariantFormValues[] | undefined;
  const index = (variants ?? []).findIndex(
    (v) => (v[field] ?? '').trim().toUpperCase() === code.toUpperCase(),
  );
  if (index < 0) {
    return false;
  }
  form.setFields([{ name: ['variants', index, field], errors: [apiError.message] }]);
  return true;
}

export function ProductCreatePage() {
  const [form] = Form.useForm<CreateFormValues>();
  const hasVariants = (Form.useWatch('has_variants', form) as boolean | undefined) ?? false;
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const { message } = App.useApp();
  const queryClient = useQueryClient();

  const create = useMutation({
    mutationFn: (values: CreateFormValues) =>
      catalogApi.createProduct({
        ...toProductFields(values),
        variants: (values.has_variants ? values.variants : values.variants.slice(0, 1)).map((v) =>
          toVariantInput(v, values.has_variants),
        ),
      }),
    onSuccess: async (product) => {
      void message.success('Product created.');
      await queryClient.invalidateQueries({ queryKey: catalogKeys.productLists });
      void navigate(to(`catalog/products/${product.id}`), { replace: true });
    },
    onError: (error) => {
      if (!markDuplicate(form, error)) {
        applyServerFieldErrors(form, error, FIELDS);
      }
    },
  });

  const showAlert =
    create.isError &&
    !['DUPLICATE_SKU', 'DUPLICATE_BARCODE'].includes(toApiError(create.error).code);

  return (
    <>
      <NxPageHeader title="New product" />
      <Form<CreateFormValues>
        form={form}
        layout="vertical"
        requiredMark="optional"
        disabled={create.isPending}
        initialValues={{
          status: 'active',
          track_stock: true,
          has_variants: false,
          variants: [{ standard_price: '' }],
        }}
        onFinish={(values) => {
          create.mutate(values);
        }}
      >
        <Card title="Details" style={{ marginBottom: 16 }}>
          <ProductFields />
        </Card>
        <Card
          title={hasVariants ? 'Variants' : 'Price and codes'}
          extra={
            <Flex align="center" gap={8}>
              <Typography.Text>Has variants</Typography.Text>
              <Form.Item name="has_variants" valuePropName="checked" noStyle>
                <Switch aria-label="Has variants" />
              </Form.Item>
            </Flex>
          }
          style={{ marginBottom: 16 }}
        >
          {hasVariants && (
            <Typography.Paragraph type="secondary">
              Each variant (size, colour, pack) has its own SKU, barcode and price. The first one is
              the default.
            </Typography.Paragraph>
          )}
          <Form.List name="variants">
            {(fields, { add, remove }) => (
              <>
                {(hasVariants ? fields : fields.slice(0, 1)).map((field, index) => (
                  <div key={field.key}>
                    {hasVariants && (
                      <Flex justify="space-between" align="center">
                        <Typography.Text strong>
                          Variant {index + 1}
                          {index === 0 ? ' (default)' : ''}
                        </Typography.Text>
                        {fields.length > 1 && (
                          <Button
                            type="text"
                            danger
                            icon={<DeleteOutlined />}
                            aria-label={`Remove variant ${String(index + 1)}`}
                            onClick={() => {
                              remove(field.name);
                            }}
                          />
                        )}
                      </Flex>
                    )}
                    <VariantFields path={[field.name]} named={hasVariants} />
                  </div>
                ))}
                {hasVariants && (
                  <Button
                    icon={<PlusOutlined />}
                    disabled={fields.length >= MAX_VARIANTS}
                    onClick={() => {
                      add({ standard_price: '' });
                    }}
                  >
                    Add variant
                  </Button>
                )}
              </>
            )}
          </Form.List>
        </Card>
        <FormAlert message={showAlert ? describeFormError(create.error) : null} />
        <Flex gap={8} justify="flex-end">
          <Button
            onClick={() => {
              void navigate(to('catalog/products'));
            }}
          >
            Cancel
          </Button>
          <Button type="primary" htmlType="submit" loading={create.isPending}>
            Create product
          </Button>
        </Flex>
      </Form>
    </>
  );
}
