import { z } from 'zod';
import { apiGet, apiGetPage, apiSend, type Page } from '@/services/api';
import { dispatchLineSchema, DISPATCH_SUPPLY_STATUSES } from './dispatchesApi';
import { orderAddressSchema } from './ordersApi';

const refSchema = z.object({ id: z.string(), name: z.string() });
const branchRefSchema = z.object({ id: z.string(), name: z.string(), code: z.string() });
const unitRefSchema = z.object({ id: z.string(), code: z.string() });

export const DELIVERY_RUN_STATUSES = ['planned', 'in_progress', 'completed', 'cancelled'] as const;
export type DeliveryRunStatus = (typeof DELIVERY_RUN_STATUSES)[number];

export const DELIVERY_STOP_STATUSES = [
  'pending',
  'out',
  'delivered',
  'failed',
  'returned',
] as const;
export type DeliveryStopStatus = (typeof DELIVERY_STOP_STATUSES)[number];

export const RETURN_REASONS = ['returned', 'damaged'] as const;
export type ReturnReason = (typeof RETURN_REASONS)[number];

export const driverSchema = z.object({
  id: z.string(),
  membership_id: z.string().nullable(),
  name: z.string(),
  phone: z.string(),
  vehicle_number: z.string(),
  active: z.boolean(),
  branches: z.array(branchRefSchema),
  created_at: z.string(),
  updated_at: z.string(),
  version: z.number().int(),
});
export type Driver = z.infer<typeof driverSchema>;

export const driverSummarySchema = z.object({
  id: z.string(),
  membership_id: z.string().nullable(),
  name: z.string(),
  phone: z.string(),
  vehicle_number: z.string(),
});

export interface CreateDriverInput {
  membership_id?: string | null;
  name: string;
  phone: string;
  vehicle_number?: string;
  branch_ids: string[];
}

export interface UpdateDriverInput {
  version: number;
  membership_id?: string | null;
  name?: string;
  phone?: string;
  vehicle_number?: string;
  active?: boolean;
  branch_ids?: string[];
}

export const deliveryReturnSchema = z.object({
  id: z.string(),
  variant_id: z.string(),
  sku: z.string(),
  name: z.string(),
  qty: z.string(),
  reason: z.enum(RETURN_REASONS),
  created_at: z.string(),
});
export type DeliveryReturn = z.infer<typeof deliveryReturnSchema>;

export const deliveryStopSchema = z.object({
  id: z.string(),
  run_id: z.string(),
  sequence: z.number().int(),
  status: z.enum(DELIVERY_STOP_STATUSES),
  dispatch_id: z.string(),
  dispatch_number: z.string(),
  dispatch_version: z.number().int(),
  supply_status: z.enum(DISPATCH_SUPPLY_STATUSES),
  customer: refSchema,
  ship_to: orderAddressSchema.nullable(),
  order_numbers: z.array(z.string()),
  proof_file_id: z.string().nullable(),
  signature_file_id: z.string().nullable(),
  cod_expected: z.string(),
  cod_collected: z.string(),
  cod_payment_mode: refSchema.nullable(),
  cod_payment_id: z.string().nullable(),
  invoice_id: z.string().nullable(),
  invoice_number: z.string().nullable(),
  invoice_total: z.string().nullable(),
  invoice_balance: z.string().nullable(),
  notes: z.string(),
  failure_reason: z.string(),
  out_at: z.string().nullable(),
  delivered_at: z.string().nullable(),
  updated_at: z.string(),
  version: z.number().int(),
  lines: z.array(dispatchLineSchema).optional(),
  returns: z.array(deliveryReturnSchema).optional(),
});
export type DeliveryStop = z.infer<typeof deliveryStopSchema>;

export const deliveryRunSchema = z.object({
  id: z.string(),
  number: z.string(),
  branch: branchRefSchema,
  business_entity_id: z.string(),
  driver: driverSummarySchema,
  run_date: z.string(),
  status: z.enum(DELIVERY_RUN_STATUSES),
  notes: z.string(),
  stop_count: z.number().int(),
  delivered_count: z.number().int(),
  failed_count: z.number().int(),
  created_by: refSchema,
  started_at: z.string().nullable(),
  completed_at: z.string().nullable(),
  created_at: z.string(),
  updated_at: z.string(),
  version: z.number().int(),
  stops: z.array(deliveryStopSchema).optional(),
});
export type DeliveryRun = z.infer<typeof deliveryRunSchema>;

export const sheetItemTotalSchema = z.object({
  variant_id: z.string(),
  sku: z.string(),
  name: z.string(),
  unit: unitRefSchema,
  total_qty: z.string(),
  delivered_qty: z.string(),
  returned_qty: z.string(),
  damaged_qty: z.string(),
});

export const dailySheetSchema = z.object({
  run: deliveryRunSchema,
  summary: z.object({
    total_stops: z.number().int(),
    pending_stops: z.number().int(),
    out_stops: z.number().int(),
    delivered_stops: z.number().int(),
    failed_stops: z.number().int(),
    total_cod_expected: z.string(),
    total_cod_collected: z.string(),
    item_totals: z.array(sheetItemTotalSchema),
  }),
});
export type DailySheet = z.infer<typeof dailySheetSchema>;

export const myDeliveryStopSchema = z.object({
  run_id: z.string(),
  run_number: z.string(),
  run_date: z.string(),
  run_status: z.enum(DELIVERY_RUN_STATUSES),
  branch: branchRefSchema,
  stop: deliveryStopSchema,
});
export type MyDeliveryStop = z.infer<typeof myDeliveryStopSchema>;

export interface DeliveryRunStopInput {
  dispatch_id: string;
  sequence?: number;
  cod_expected?: string;
  notes?: string;
}

export interface CreateDeliveryRunInput {
  branch_id: string;
  driver_id: string;
  run_date?: string;
  notes?: string;
  stops: DeliveryRunStopInput[];
}

export interface DeliveryReturnInput {
  variant_id: string;
  qty: string;
  reason: ReturnReason;
}

export interface StopDeliverInput {
  version: number;
  proof_file_id?: string | null;
  signature_file_id?: string | null;
  cod_collected?: string;
  cod_payment_mode_id?: string;
  notes?: string;
  returns?: DeliveryReturnInput[];
  allow_negative_stock?: boolean;
}

export interface StopFailInput {
  version: number;
  reason: string;
  notes?: string;
  returns?: DeliveryReturnInput[];
  allow_negative_stock?: boolean;
}

export const deliveryKeys = {
  all: ['delivery'] as const,
  drivers: (params: Readonly<Record<string, string>>) => ['delivery', 'drivers', params] as const,
  runs: (params: Readonly<Record<string, string>>) => ['delivery', 'runs', params] as const,
  run: (id: string) => ['delivery', 'run', id] as const,
  sheet: (id: string) => ['delivery', 'sheet', id] as const,
  mine: (params: Readonly<Record<string, string>>) => ['delivery', 'mine', params] as const,
};

export const deliveryApi = {
  drivers: (params: Readonly<Record<string, string>>): Promise<Page<Driver>> =>
    apiGetPage('/api/v1/drivers', driverSchema, params),

  createDriver: (input: CreateDriverInput): Promise<Driver> =>
    apiSend('POST', '/api/v1/drivers', input, driverSchema),

  updateDriver: (id: string, input: UpdateDriverInput): Promise<Driver> =>
    apiSend('PATCH', `/api/v1/drivers/${id}`, input, driverSchema),

  deliveryRuns: (params: Readonly<Record<string, string>>): Promise<Page<DeliveryRun>> =>
    apiGetPage('/api/v1/delivery-runs', deliveryRunSchema, params),

  deliveryRun: (id: string): Promise<DeliveryRun> =>
    apiGet(`/api/v1/delivery-runs/${id}`, deliveryRunSchema),

  dailySheet: (id: string): Promise<DailySheet> =>
    apiGet(`/api/v1/delivery-runs/${id}/sheet`, dailySheetSchema),

  createDeliveryRun: (
    input: CreateDeliveryRunInput,
    idempotencyKey: string,
  ): Promise<DeliveryRun> =>
    apiSend('POST', '/api/v1/delivery-runs', input, deliveryRunSchema, {
      headers: { 'Idempotency-Key': idempotencyKey },
    }),

  addRunStops: (
    id: string,
    input: { version?: number; stops: DeliveryRunStopInput[] },
  ): Promise<DeliveryRun> =>
    apiSend('POST', `/api/v1/delivery-runs/${id}/stops`, input, deliveryRunSchema),

  myDeliveries: (params: Readonly<Record<string, string>>): Promise<Page<MyDeliveryStop>> =>
    apiGetPage('/api/v1/deliveries/mine', myDeliveryStopSchema, params),

  startStop: (id: string, version: number, notes?: string): Promise<DeliveryStop> =>
    apiSend('POST', `/api/v1/delivery-stops/${id}/out`, { version, notes }, deliveryStopSchema),

  deliverStop: (
    id: string,
    input: StopDeliverInput,
    idempotencyKey: string,
  ): Promise<DeliveryStop> =>
    apiSend('POST', `/api/v1/delivery-stops/${id}/delivered`, input, deliveryStopSchema, {
      headers: { 'Idempotency-Key': idempotencyKey },
    }),

  failStop: (id: string, input: StopFailInput): Promise<DeliveryStop> =>
    apiSend('POST', `/api/v1/delivery-stops/${id}/failed`, input, deliveryStopSchema),
};
