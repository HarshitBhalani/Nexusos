import { z } from 'zod';
import { apiGet, apiGetPage, apiSend, apiSendNoContent, type Page } from '@/services/api';

/** Schemas and calls for the catalogue (server/api/openapi.yaml, tag `catalogue`). */

const money = z.string();
const nullableMoney = z.string().nullable();

export const refSchema = z.object({ id: z.string(), name: z.string() });
export type Ref = z.infer<typeof refSchema>;

export const unitRefSchema = z.object({
  id: z.string(),
  code: z.string(),
  decimals_allowed: z.number().int(),
});

export const recordStatusSchema = z.enum(['active', 'inactive']);
export type RecordStatusValue = z.infer<typeof recordStatusSchema>;

export const categorySchema = z.object({
  id: z.string(),
  parent_id: z.string().nullable(),
  name: z.string(),
  sort_order: z.number().int(),
  archived_at: z.string().nullable(),
  version: z.number().int(),
});
export type Category = z.infer<typeof categorySchema>;

export interface CategoryInput {
  name: string;
  parent_id?: string | null | undefined;
  sort_order?: number | undefined;
}

export const brandSchema = z.object({
  id: z.string(),
  name: z.string(),
  archived_at: z.string().nullable(),
  version: z.number().int(),
});
export type Brand = z.infer<typeof brandSchema>;

export const unitSchema = z.object({
  id: z.string(),
  code: z.string(),
  name: z.string(),
  decimals_allowed: z.number().int(),
  archived_at: z.string().nullable(),
  version: z.number().int(),
});
export type Unit = z.infer<typeof unitSchema>;

export interface UnitInput {
  code: string;
  name: string;
  decimals_allowed?: number | undefined;
  version?: number | undefined;
}

export const taxRateSchema = z.object({
  id: z.string(),
  rate: z.string(),
  cess_rate: z.string(),
  effective_from: z.string(),
  effective_to: z.string().nullable(),
});
export type TaxRate = z.infer<typeof taxRateSchema>;

export const supplyKindSchema = z.enum(['goods', 'services']);
export type SupplyKind = z.infer<typeof supplyKindSchema>;

export const taxClassSchema = z.object({
  id: z.string(),
  name: z.string(),
  jurisdiction: z.string(),
  supply_kind: supplyKindSchema,
  code: z.string(),
  current_rate: taxRateSchema.nullable(),
  rates: z.array(taxRateSchema),
  archived_at: z.string().nullable(),
  version: z.number().int(),
});
export type TaxClass = z.infer<typeof taxClassSchema>;

export interface TaxClassInput {
  name: string;
  supply_kind: SupplyKind;
  code: string;
  rate: string;
  cess_rate?: string | undefined;
  effective_from?: string | undefined;
}

export interface TaxClassUpdate {
  name: string;
  supply_kind: SupplyKind;
  code: string;
  version: number;
}

export interface TaxRateInput {
  rate: string;
  cess_rate?: string | undefined;
  effective_from: string;
}

export const variantSchema = z.object({
  id: z.string(),
  name: z.string(),
  sku: z.string(),
  barcode: z.string().nullable(),
  attributes: z.record(z.string(), z.string()),
  standard_price: money,
  mrp: nullableMoney,
  cost_price: nullableMoney,
  is_default: z.boolean(),
  status: recordStatusSchema,
  archived_at: z.string().nullable(),
  version: z.number().int(),
});
export type Variant = z.infer<typeof variantSchema>;

export interface VariantInput {
  name?: string | undefined;
  sku?: string | undefined;
  barcode?: string | null | undefined;
  attributes?: Record<string, string> | undefined;
  standard_price: string;
  mrp?: string | null | undefined;
  cost_price?: string | null | undefined;
  status?: RecordStatusValue | undefined;
}

export interface VariantUpdate extends VariantInput {
  is_default?: boolean | undefined;
  version: number;
}

export const productSchema = z.object({
  id: z.string(),
  name: z.string(),
  description: z.string(),
  category: refSchema.nullable(),
  brand: refSchema.nullable(),
  unit: unitRefSchema,
  tax_class: refSchema.nullable(),
  has_variants: z.boolean(),
  track_stock: z.boolean(),
  status: recordStatusSchema,
  archived_at: z.string().nullable(),
  created_at: z.string(),
  updated_at: z.string(),
  version: z.number().int(),
  variants: z.array(variantSchema),
});
export type Product = z.infer<typeof productSchema>;

export interface ProductFields {
  name: string;
  description?: string | undefined;
  category_id?: string | null | undefined;
  brand_id?: string | null | undefined;
  unit_id: string;
  tax_class_id?: string | null | undefined;
  has_variants?: boolean | undefined;
  track_stock?: boolean | undefined;
  status?: RecordStatusValue | undefined;
}

export interface ProductInput extends ProductFields {
  variants: VariantInput[];
}

export interface ProductUpdate extends ProductFields {
  version: number;
}

export const imageLinkSchema = z.object({
  id: z.string(),
  url: z.string(),
  expires_at: z.string(),
});

export const productListItemSchema = z.object({
  id: z.string(),
  name: z.string(),
  category: refSchema.nullable(),
  brand: refSchema.nullable(),
  unit: unitRefSchema,
  tax_class: refSchema.nullable(),
  has_variants: z.boolean(),
  variant_count: z.number().int(),
  default_variant: z.object({
    id: z.string(),
    sku: z.string(),
    barcode: z.string().nullable(),
    standard_price: money,
    mrp: nullableMoney,
  }),
  primary_image: imageLinkSchema.nullable(),
  status: recordStatusSchema,
  archived_at: z.string().nullable(),
  updated_at: z.string(),
});
export type ProductListItem = z.infer<typeof productListItemSchema>;

export const productImageSchema = z.object({
  id: z.string(),
  file_id: z.string(),
  position: z.number().int(),
  content_type: z.string(),
  width: z.number().int().nullable(),
  height: z.number().int().nullable(),
  url: z.string().nullable(),
  url_expires_at: z.string().nullable(),
});
export type ProductImage = z.infer<typeof productImageSchema>;

const id = (value: string) => encodeURIComponent(value);
const archivedParam = (includeArchived: boolean) =>
  includeArchived ? { params: { include_archived: 'true' } } : undefined;

export const catalogApi = {
  categories: (includeArchived = false): Promise<Category[]> =>
    apiGet('/api/v1/categories', z.array(categorySchema), archivedParam(includeArchived)),
  createCategory: (input: CategoryInput): Promise<Category> =>
    apiSend('POST', '/api/v1/categories', input, categorySchema),
  updateCategory: (categoryId: string, input: CategoryInput & { version: number }) =>
    apiSend('PATCH', `/api/v1/categories/${id(categoryId)}`, input, categorySchema),
  archiveCategory: (categoryId: string) =>
    apiSendNoContent('POST', `/api/v1/categories/${id(categoryId)}/archive`),
  restoreCategory: (categoryId: string) =>
    apiSendNoContent('POST', `/api/v1/categories/${id(categoryId)}/restore`),

  brands: (includeArchived = false): Promise<Brand[]> =>
    apiGet('/api/v1/brands', z.array(brandSchema), archivedParam(includeArchived)),
  createBrand: (input: { name: string }): Promise<Brand> =>
    apiSend('POST', '/api/v1/brands', input, brandSchema),
  updateBrand: (brandId: string, input: { name: string; version: number }) =>
    apiSend('PATCH', `/api/v1/brands/${id(brandId)}`, input, brandSchema),
  archiveBrand: (brandId: string) =>
    apiSendNoContent('POST', `/api/v1/brands/${id(brandId)}/archive`),
  restoreBrand: (brandId: string) =>
    apiSendNoContent('POST', `/api/v1/brands/${id(brandId)}/restore`),

  units: (includeArchived = false): Promise<Unit[]> =>
    apiGet('/api/v1/units', z.array(unitSchema), archivedParam(includeArchived)),
  createUnit: (input: UnitInput): Promise<Unit> =>
    apiSend('POST', '/api/v1/units', input, unitSchema),
  updateUnit: (unitId: string, input: UnitInput & { version: number }) =>
    apiSend('PATCH', `/api/v1/units/${id(unitId)}`, input, unitSchema),
  archiveUnit: (unitId: string) => apiSendNoContent('POST', `/api/v1/units/${id(unitId)}/archive`),
  restoreUnit: (unitId: string) => apiSendNoContent('POST', `/api/v1/units/${id(unitId)}/restore`),

  taxClasses: (includeArchived = false): Promise<TaxClass[]> =>
    apiGet('/api/v1/tax-classes', z.array(taxClassSchema), archivedParam(includeArchived)),
  createTaxClass: (input: TaxClassInput): Promise<TaxClass> =>
    apiSend('POST', '/api/v1/tax-classes', input, taxClassSchema),
  updateTaxClass: (classId: string, input: TaxClassUpdate) =>
    apiSend('PATCH', `/api/v1/tax-classes/${id(classId)}`, input, taxClassSchema),
  addTaxRate: (classId: string, input: TaxRateInput) =>
    apiSend('POST', `/api/v1/tax-classes/${id(classId)}/rates`, input, taxClassSchema),
  deleteTaxRate: (classId: string, rateId: string) =>
    apiSend(
      'DELETE',
      `/api/v1/tax-classes/${id(classId)}/rates/${id(rateId)}`,
      undefined,
      taxClassSchema,
    ),
  archiveTaxClass: (classId: string) =>
    apiSendNoContent('POST', `/api/v1/tax-classes/${id(classId)}/archive`),
  restoreTaxClass: (classId: string) =>
    apiSendNoContent('POST', `/api/v1/tax-classes/${id(classId)}/restore`),

  products: (params: Record<string, string>): Promise<Page<ProductListItem>> =>
    apiGetPage('/api/v1/products', productListItemSchema, params),
  product: (productId: string): Promise<Product> =>
    apiGet(`/api/v1/products/${id(productId)}`, productSchema),
  createProduct: (input: ProductInput): Promise<Product> =>
    apiSend('POST', '/api/v1/products', input, productSchema),
  updateProduct: (productId: string, input: ProductUpdate): Promise<Product> =>
    apiSend('PATCH', `/api/v1/products/${id(productId)}`, input, productSchema),
  archiveProduct: (productId: string) =>
    apiSendNoContent('POST', `/api/v1/products/${id(productId)}/archive`),
  restoreProduct: (productId: string) =>
    apiSendNoContent('POST', `/api/v1/products/${id(productId)}/restore`),

  addVariant: (productId: string, input: VariantInput): Promise<Product> =>
    apiSend('POST', `/api/v1/products/${id(productId)}/variants`, input, productSchema),
  updateVariant: (productId: string, variantId: string, input: VariantUpdate): Promise<Product> =>
    apiSend(
      'PATCH',
      `/api/v1/products/${id(productId)}/variants/${id(variantId)}`,
      input,
      productSchema,
    ),
  archiveVariant: (productId: string, variantId: string): Promise<Product> =>
    apiSend(
      'POST',
      `/api/v1/products/${id(productId)}/variants/${id(variantId)}/archive`,
      undefined,
      productSchema,
    ),
  restoreVariant: (productId: string, variantId: string): Promise<Product> =>
    apiSend(
      'POST',
      `/api/v1/products/${id(productId)}/variants/${id(variantId)}/restore`,
      undefined,
      productSchema,
    ),

  images: (productId: string): Promise<ProductImage[]> =>
    apiGet(`/api/v1/products/${id(productId)}/images`, z.array(productImageSchema)),
  addImage: (productId: string, fileId: string): Promise<ProductImage[]> =>
    apiSend(
      'POST',
      `/api/v1/products/${id(productId)}/images`,
      { file_id: fileId },
      z.array(productImageSchema),
    ),
  reorderImages: (productId: string, imageIds: string[]): Promise<ProductImage[]> =>
    apiSend(
      'PUT',
      `/api/v1/products/${id(productId)}/images/order`,
      { image_ids: imageIds },
      z.array(productImageSchema),
    ),
  removeImage: (productId: string, imageId: string): Promise<ProductImage[]> =>
    apiSend(
      'DELETE',
      `/api/v1/products/${id(productId)}/images/${id(imageId)}`,
      undefined,
      z.array(productImageSchema),
    ),
};

export const catalogKeys = {
  all: ['catalog'] as const,
  categories: (includeArchived = false) => ['catalog', 'categories', includeArchived] as const,
  brands: (includeArchived = false) => ['catalog', 'brands', includeArchived] as const,
  units: (includeArchived = false) => ['catalog', 'units', includeArchived] as const,
  taxClasses: (includeArchived = false) => ['catalog', 'tax-classes', includeArchived] as const,
  products: (params: Record<string, string>) => ['catalog', 'products', 'list', params] as const,
  productLists: ['catalog', 'products', 'list'] as const,
  product: (productId: string) => ['catalog', 'products', 'detail', productId] as const,
  images: (productId: string) => ['catalog', 'products', 'images', productId] as const,
};
