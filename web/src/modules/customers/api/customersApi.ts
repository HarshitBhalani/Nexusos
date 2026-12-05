import { z } from 'zod';
import { apiGet, apiGetPage, apiSend, apiSendNoContent, type Page } from '@/services/api';

/** Schemas and calls for customers and customer groups (tag `customers`). */

const refSchema = z.object({ id: z.string(), name: z.string() });

export const customerTypeSchema = z.enum(['retail', 'business']);
export type CustomerType = z.infer<typeof customerTypeSchema>;
export const gstRegistrationSchema = z.enum(['registered', 'unregistered', 'composition', 'sez']);
export type GstRegistration = z.infer<typeof gstRegistrationSchema>;
export const approvalStatusSchema = z.enum(['pending', 'approved', 'rejected']);
export type ApprovalStatus = z.infer<typeof approvalStatusSchema>;
const statusSchema = z.enum(['active', 'inactive']);
export type CustomerStatus = z.infer<typeof statusSchema>;

export const GST_REGISTRATION_LABELS: Readonly<Record<GstRegistration, string>> = {
  registered: 'Registered (regular)',
  composition: 'Composition',
  sez: 'SEZ',
  unregistered: 'Unregistered',
};

export const customerContactSchema = z.object({
  id: z.string(),
  name: z.string(),
  designation: z.string(),
  phone: z.string().nullable(),
  email: z.string().nullable(),
  is_primary: z.boolean(),
});
export type CustomerContact = z.infer<typeof customerContactSchema>;

export interface CustomerContactInput {
  name: string;
  designation?: string | undefined;
  phone?: string | null | undefined;
  email?: string | null | undefined;
  is_primary?: boolean | undefined;
}

export const customerAddressSchema = z.object({
  id: z.string(),
  label: z.string(),
  line1: z.string(),
  line2: z.string(),
  city: z.string(),
  state: z.string(),
  state_code: z.string().nullable(),
  postal_code: z.string(),
  country: z.string(),
  is_default_billing: z.boolean(),
  is_default_shipping: z.boolean(),
});
export type CustomerAddress = z.infer<typeof customerAddressSchema>;

export interface CustomerAddressInput {
  label?: string | undefined;
  line1: string;
  line2?: string | undefined;
  city?: string | undefined;
  state?: string | undefined;
  state_code?: string | null | undefined;
  postal_code?: string | undefined;
  country?: string | undefined;
  is_default_billing?: boolean | undefined;
  is_default_shipping?: boolean | undefined;
}

export const customerSchema = z.object({
  id: z.string(),
  code: z.string(),
  name: z.string(),
  legal_name: z.string(),
  type: customerTypeSchema,
  group: refSchema.nullable(),
  is_group_billing_account: z.boolean(),
  price_group: refSchema.nullable(),
  phone: z.string().nullable(),
  email: z.string().nullable(),
  gst_registration: gstRegistrationSchema,
  gstin: z.string().nullable(),
  state_code: z.string().nullable(),
  credit_limit: z.string().nullable(),
  credit_days: z.number().int().nullable(),
  opening_balance: z.string(),
  approval_status: approvalStatusSchema,
  approval_note: z.string(),
  reviewed_by: z.string().nullable(),
  reviewed_at: z.string().nullable(),
  status: statusSchema,
  notes: z.string(),
  archived_at: z.string().nullable(),
  created_by: z.string().nullable(),
  created_at: z.string(),
  updated_at: z.string(),
  version: z.number().int(),
  contacts: z.array(customerContactSchema),
  addresses: z.array(customerAddressSchema),
});
export type Customer = z.infer<typeof customerSchema>;

export const customerListItemSchema = z.object({
  id: z.string(),
  code: z.string(),
  name: z.string(),
  type: customerTypeSchema,
  group: refSchema.nullable(),
  price_group: refSchema.nullable(),
  phone: z.string().nullable(),
  email: z.string().nullable(),
  gst_registration: gstRegistrationSchema,
  gstin: z.string().nullable(),
  state_code: z.string().nullable(),
  credit_limit: z.string().nullable(),
  approval_status: approvalStatusSchema,
  status: statusSchema,
  archived_at: z.string().nullable(),
  created_at: z.string(),
  updated_at: z.string(),
});
export type CustomerListItem = z.infer<typeof customerListItemSchema>;

/** Editable customer fields (create and PATCH share them; PATCH accepts nulls to clear). */
export interface CustomerFields {
  name: string;
  legal_name?: string | null | undefined;
  type?: CustomerType | undefined;
  group_id?: string | null | undefined;
  price_group_id?: string | null | undefined;
  phone?: string | null | undefined;
  email?: string | null | undefined;
  gst_registration?: GstRegistration | undefined;
  gstin?: string | null | undefined;
  state_code?: string | null | undefined;
  credit_limit?: string | null | undefined;
  credit_days?: number | null | undefined;
  opening_balance?: string | null | undefined;
  status?: CustomerStatus | undefined;
  notes?: string | null | undefined;
}

export interface CustomerInput extends CustomerFields {
  code?: string | undefined;
  contacts?: CustomerContactInput[] | undefined;
  addresses?: CustomerAddressInput[] | undefined;
}

export const customerGroupSchema = z.object({
  id: z.string(),
  name: z.string(),
  parent_customer: z.object({ id: z.string(), code: z.string(), name: z.string() }).nullable(),
  credit_limit: z.string().nullable(),
  credit_days: z.number().int().nullable(),
  member_count: z.number().int(),
  archived_at: z.string().nullable(),
  version: z.number().int(),
});
export type CustomerGroup = z.infer<typeof customerGroupSchema>;

export interface CustomerGroupPatch {
  name?: string | undefined;
  parent_customer_id?: string | null | undefined;
  credit_limit?: string | null | undefined;
  credit_days?: number | null | undefined;
  version: number;
}

export const priceGroupRefSchema = z.object({
  id: z.string(),
  name: z.string(),
  archived_at: z.string().nullable(),
});

const id = (value: string) => encodeURIComponent(value);

export const customersApi = {
  customers: (params: Record<string, string>): Promise<Page<CustomerListItem>> =>
    apiGetPage('/api/v1/customers', customerListItemSchema, params),
  customer: (customerId: string): Promise<Customer> =>
    apiGet(`/api/v1/customers/${id(customerId)}`, customerSchema),
  create: (input: CustomerInput): Promise<Customer> =>
    apiSend('POST', '/api/v1/customers', input, customerSchema),
  update: (customerId: string, input: Partial<CustomerFields> & { version: number }) =>
    apiSend('PATCH', `/api/v1/customers/${id(customerId)}`, input, customerSchema),
  approve: (customerId: string, version: number, note?: string) =>
    apiSend(
      'POST',
      `/api/v1/customers/${id(customerId)}/approve`,
      { version, note },
      customerSchema,
    ),
  reject: (customerId: string, version: number, note: string) =>
    apiSend(
      'POST',
      `/api/v1/customers/${id(customerId)}/reject`,
      { version, note },
      customerSchema,
    ),
  archive: (customerId: string) =>
    apiSendNoContent('POST', `/api/v1/customers/${id(customerId)}/archive`),
  restore: (customerId: string) =>
    apiSendNoContent('POST', `/api/v1/customers/${id(customerId)}/restore`),

  addContact: (customerId: string, input: CustomerContactInput) =>
    apiSend('POST', `/api/v1/customers/${id(customerId)}/contacts`, input, customerSchema),
  replaceContact: (customerId: string, contactId: string, input: CustomerContactInput) =>
    apiSend(
      'PUT',
      `/api/v1/customers/${id(customerId)}/contacts/${id(contactId)}`,
      input,
      customerSchema,
    ),
  deleteContact: (customerId: string, contactId: string) =>
    apiSend(
      'DELETE',
      `/api/v1/customers/${id(customerId)}/contacts/${id(contactId)}`,
      undefined,
      customerSchema,
    ),
  addAddress: (customerId: string, input: CustomerAddressInput) =>
    apiSend('POST', `/api/v1/customers/${id(customerId)}/addresses`, input, customerSchema),
  replaceAddress: (customerId: string, addressId: string, input: CustomerAddressInput) =>
    apiSend(
      'PUT',
      `/api/v1/customers/${id(customerId)}/addresses/${id(addressId)}`,
      input,
      customerSchema,
    ),
  deleteAddress: (customerId: string, addressId: string) =>
    apiSend(
      'DELETE',
      `/api/v1/customers/${id(customerId)}/addresses/${id(addressId)}`,
      undefined,
      customerSchema,
    ),

  groups: (includeArchived = false): Promise<CustomerGroup[]> =>
    apiGet(
      '/api/v1/customer-groups',
      z.array(customerGroupSchema),
      includeArchived ? { params: { include_archived: 'true' } } : undefined,
    ),
  createGroup: (input: {
    name: string;
    credit_limit?: string | null;
    credit_days?: number | null;
  }) => apiSend('POST', '/api/v1/customer-groups', input, customerGroupSchema),
  updateGroup: (groupId: string, input: CustomerGroupPatch) =>
    apiSend('PATCH', `/api/v1/customer-groups/${id(groupId)}`, input, customerGroupSchema),
  archiveGroup: (groupId: string) =>
    apiSendNoContent('POST', `/api/v1/customer-groups/${id(groupId)}/archive`),
  restoreGroup: (groupId: string) =>
    apiSendNoContent('POST', `/api/v1/customer-groups/${id(groupId)}/restore`),

  /** Price groups, for assigning customers (needs pricing.price.view). */
  priceGroups: () => apiGet('/api/v1/price-groups', z.array(priceGroupRefSchema)),
};

export const customerKeys = {
  lists: ['customers', 'list'] as const,
  list: (params: Record<string, string>) => ['customers', 'list', params] as const,
  detail: (customerId: string) => ['customers', 'detail', customerId] as const,
  groups: (includeArchived = false) => ['customers', 'groups', includeArchived] as const,
  priceGroups: ['pricing', 'price-groups', 'refs'] as const,
};
