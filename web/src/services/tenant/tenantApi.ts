import { z } from 'zod';
import { apiGet, apiSend } from '@/services/api';
import { tenantStatusSchema } from '@/services/auth/schemas';

/** Schemas and calls for /business-entities, /branches, /roles and /permissions/catalogue. */

/** Response addresses are read leniently (a missing line may come back as null). */
export const addressSchema = z.object({
  line1: z.string().nullish(),
  line2: z.string().nullish(),
  city: z.string().nullish(),
  state: z.string().nullish(),
  postal_code: z.string().nullish(),
  country: z.string().nullish(),
});
export type Address = z.infer<typeof addressSchema>;

export interface AddressInput {
  line1?: string | undefined;
  line2?: string | undefined;
  city?: string | undefined;
  state?: string | undefined;
  postal_code?: string | undefined;
  country?: string | undefined;
}

export const taxRegimeSchema = z.enum(['gst_regular', 'gst_composition', 'unregistered']);
export type TaxRegime = z.infer<typeof taxRegimeSchema>;

export const businessEntitySchema = z.object({
  id: z.string(),
  legal_name: z.string(),
  tax_regime: taxRegimeSchema,
  tax_id: z.string().nullable(),
  registration_state_code: z.string().nullable(),
  address: addressSchema,
  is_default: z.boolean(),
  version: z.number().int(),
});
export type BusinessEntity = z.infer<typeof businessEntitySchema>;

export interface BusinessEntityInput {
  legal_name: string;
  tax_regime: TaxRegime;
  tax_id?: string | undefined;
  address?: AddressInput | undefined;
  is_default?: boolean | undefined;
}

export const branchStatusSchema = z.enum(['active', 'inactive']);
export type BranchStatus = z.infer<typeof branchStatusSchema>;

export const branchSchema = z.object({
  id: z.string(),
  business_entity_id: z.string(),
  name: z.string(),
  code: z.string(),
  address: addressSchema,
  state_code: z.string().nullable(),
  timezone: z.string(),
  phone: z.string().nullable(),
  status: branchStatusSchema,
  is_default: z.boolean(),
  version: z.number().int(),
});
export type Branch = z.infer<typeof branchSchema>;

export interface BranchInput {
  business_entity_id: string;
  name: string;
  code: string;
  address?: AddressInput | undefined;
  state_code?: string | undefined;
  timezone?: string | undefined;
  phone?: string | undefined;
  is_default?: boolean | undefined;
}

export const roleSchema = z.object({
  id: z.string(),
  key: z.string(),
  name: z.string(),
  description: z.string(),
  is_system: z.boolean(),
  is_owner: z.boolean(),
  permissions: z.array(z.string()),
  version: z.number().int(),
});
export type Role = z.infer<typeof roleSchema>;

export const permissionDefinitionSchema = z.object({
  key: z.string(),
  module: z.string(),
  description: z.string(),
  branch_scoped: z.boolean(),
  sensitive: z.boolean(),
});
export type PermissionDefinition = z.infer<typeof permissionDefinitionSchema>;

/** Optional workspaces a business can turn on; management is always available. */
export const MODULE_KEYS = ['retail', 'bulk'] as const;
export type ModuleKey = (typeof MODULE_KEYS)[number];

export const DATE_FORMATS = ['DD/MM/YYYY', 'MM/DD/YYYY', 'YYYY-MM-DD'] as const;
export type DateFormat = (typeof DATE_FORMATS)[number];

export const tenantDetailSchema = z.object({
  id: z.string(),
  name: z.string(),
  slug: z.string(),
  status: tenantStatusSchema,
  country: z.string(),
  currency: z.string(),
  timezone: z.string(),
  state: z.string().nullable(),
  city: z.string().nullable(),
  created_at: z.string(),
  settings: z.object({
    date_format: z.string(),
    fy_start_month: z.number().int(),
    enabled_modules: z.array(z.string()),
  }),
  version: z.number().int(),
});
export type TenantDetail = z.infer<typeof tenantDetailSchema>;

/** PATCH /tenant: omitted fields are unchanged; `null` clears state or city. */
export interface TenantPatch {
  name?: string | undefined;
  timezone?: string | undefined;
  state?: string | null | undefined;
  city?: string | null | undefined;
  date_format?: string | undefined;
  fy_start_month?: number | undefined;
  enabled_modules?: string[] | undefined;
  version: number;
}

const id = (value: string) => encodeURIComponent(value);

export const tenantApi = {
  tenant: (): Promise<TenantDetail> => apiGet('/api/v1/tenant', tenantDetailSchema),
  updateTenant: (input: TenantPatch): Promise<TenantDetail> =>
    apiSend('PATCH', '/api/v1/tenant', input, tenantDetailSchema),

  businessEntities: (): Promise<BusinessEntity[]> =>
    apiGet('/api/v1/business-entities', z.array(businessEntitySchema)),
  createBusinessEntity: (input: BusinessEntityInput): Promise<BusinessEntity> =>
    apiSend('POST', '/api/v1/business-entities', input, businessEntitySchema),
  updateBusinessEntity: (
    entityId: string,
    input: BusinessEntityInput & { version: number },
  ): Promise<BusinessEntity> =>
    apiSend('PATCH', `/api/v1/business-entities/${id(entityId)}`, input, businessEntitySchema),

  branches: (): Promise<Branch[]> => apiGet('/api/v1/branches', z.array(branchSchema)),
  createBranch: (input: BranchInput): Promise<Branch> =>
    apiSend('POST', '/api/v1/branches', input, branchSchema),
  updateBranch: (
    branchId: string,
    input: BranchInput & { status?: BranchStatus | undefined; version: number },
  ): Promise<Branch> => apiSend('PATCH', `/api/v1/branches/${id(branchId)}`, input, branchSchema),

  roles: (): Promise<Role[]> => apiGet('/api/v1/roles', z.array(roleSchema)),
  permissionCatalogue: (): Promise<PermissionDefinition[]> =>
    apiGet('/api/v1/permissions/catalogue', z.array(permissionDefinitionSchema)),
};

export const tenantQueryKey = ['tenant', 'detail'] as const;
export const branchesQueryKey = ['tenant', 'branches'] as const;
export const businessEntitiesQueryKey = ['tenant', 'business-entities'] as const;
export const rolesQueryKey = ['access', 'roles'] as const;
export const permissionCatalogueQueryKey = ['access', 'permission-catalogue'] as const;
