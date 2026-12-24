import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { fail, ok, type MockApi, type MockReply } from '@/services/api/testing/mockAdapter';
import { resetAuthStore } from '@/stores/authStore';
import { mockAppApi } from '@/test/appApi';
import { authSession, permissions } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';
import { ordersToCsv } from '../model/labels';

const page = (items: unknown[]): MockReply => ({
  status: 200,
  body: {
    success: true,
    data: items,
    meta: { page: 1, page_size: 25, total: items.length, total_pages: 1 },
  },
});

const BRANCH = { id: 'b-1', name: 'Andheri', code: 'AND', is_default: true, accessible: true };
const BRANCH_REF = { id: 'b-1', name: 'Andheri', code: 'AND' };
const CUST_REF = { id: 'c-1', name: 'Metro Supermart' };

const ORDER_TYPES = [
  {
    id: 'ot-dc',
    key: 'dc',
    name: 'Delivery Challan',
    is_system: true,
    stock_deduction_point: 'delivery',
    invoice_issuance_point: 'dispatch',
    requires_delivery: true,
    requires_customer: true,
    active: true,
    position: 1,
    updated_at: '2026-12-01T10:00:00Z',
    version: 1,
  },
];

function sampleOrder(overrides: Record<string, unknown> = {}) {
  return {
    id: 'o-1',
    number: null,
    draft_ref: 'DRAFT-000001',
    type: { id: 'ot-dc', key: 'dc', name: 'Delivery Challan' },
    branch: BRANCH_REF,
    customer: CUST_REF,
    customer_name: 'Metro Supermart',
    customer_phone: null,
    ship_to: {
      address_id: 'a-1',
      label: 'Warehouse',
      line1: '10 Market Rd',
      line2: '',
      city: 'Mumbai',
      state: 'Maharashtra',
      state_code: '27',
      postal_code: '400001',
      country: 'IN',
    },
    order_date: '2026-12-10',
    required_by_at: '2026-12-11T10:00:00Z',
    status: 'draft',
    supply_status: 'not_supplied',
    invoice_status: 'none',
    late: false,
    doc_kind: 'tax_invoice',
    place_of_supply_state: '27',
    inter_state: false,
    pricing_tax_mode: 'exclusive',
    tax_rule_version: 'v1',
    discount_total: '0.00',
    subtotal: '1000.00',
    cgst_total: '90.00',
    sgst_total: '90.00',
    igst_total: '0.00',
    cess_total: '0.00',
    tax_total: '180.00',
    round_off: '0.00',
    grand_total: '1180.00',
    notes: 'Urgent morning delivery',
    line_count: 1,
    quotation_id: null,
    quotation_number: null,
    created_by: { id: 'u-1', name: 'Asha' },
    created_at: '2026-12-10T09:00:00Z',
    confirmed_by: null,
    confirmed_at: null,
    cancelled_by: null,
    cancelled_at: null,
    cancel_reason: '',
    updated_at: '2026-12-10T09:00:00Z',
    version: 1,
    lines: [
      {
        id: 'ol-1',
        position: 1,
        variant_id: 'v-tea',
        sku: 'TEA-1KG',
        name: 'Assam Tea 1kg',
        hsn_code: '0902',
        unit: { id: 'un-1', code: 'PCS' },
        qty: '10.0000',
        unit_price: '100.00',
        standard_price: '100.00',
        price_source: 'standard',
        price_source_ref_id: null,
        price_overridden: false,
        discount_percent: '0',
        discount: '0.00',
        tax_rate: '18',
        cess_rate: '0',
        taxable_value: '1000.00',
        cgst: '90.00',
        sgst: '90.00',
        igst: '0.00',
        cess: '0.00',
        tax_total: '180.00',
        line_total: '1180.00',
        dispatched_qty: '0',
        invoiced_qty: '0',
        available: '25.0000',
        reservation: null,
      },
    ],
    history: [
      {
        from_status: null,
        to_status: 'draft',
        actor: { id: 'u-1', name: 'Asha' },
        reason: '',
        at: '2026-12-10T09:00:00Z',
      },
    ],
    ...overrides,
  };
}

describe('orders UI (Phase 6F)', () => {
  let api: MockApi | undefined;

  beforeEach(() => {
    resetAuthStore();
  });

  afterEach(() => {
    api?.restore();
    api = undefined;
  });

  it('builds CSV safely from orders list', () => {
    const o = sampleOrder({
      number: 'ORD2627-00005',
      status: 'confirmed',
      late: true,
      customer_name: 'A "Quoted" Mart',
      customer: null,
    });
    const csv = ordersToCsv([o as never]);
    expect(csv).toContain('"ORD2627-00005"');
    expect(csv).toContain('"A ""Quoted"" Mart"');
    expect(csv).toContain('"Yes"');
  });

  it('renders Orders list with late badge and switches to Kanban board', async () => {
    const user = userEvent.setup();
    const o1 = sampleOrder({ id: 'o-1', draft_ref: 'DRAFT-000001', status: 'draft' });
    const o2 = sampleOrder({
      id: 'o-2',
      number: 'ORD2627-00012',
      status: 'confirmed',
      late: true,
    });
    api = mockAppApi({
      session: authSession(),
      permissions: permissions([], true),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/me/branches') return ok([BRANCH]);
        if (req.method === 'GET' && req.path === '/api/v1/order-types') return page(ORDER_TYPES);
        if (req.method === 'GET' && req.path === '/api/v1/orders') return page([o1, o2]);
        return undefined;
      },
    });

    renderApp('/t/acme/bulk/orders');

    expect(await screen.findByText('ORD2627-00012', {}, FIND_OPTS)).toBeInTheDocument();
    expect(screen.getByText('Late')).toBeInTheDocument();

    await user.click(screen.getByText('Board'));
    expect(await screen.findByText('In progress', {}, FIND_OPTS)).toBeInTheDocument();
    expect(screen.getByText('Ready')).toBeInTheDocument();
  });

  it('confirms an order on OrderDetailPage and handles CREDIT_LIMIT_EXCEEDED override', async () => {
    const user = userEvent.setup();
    let current = sampleOrder();
    let confirmCalls = 0;

    api = mockAppApi({
      session: authSession(),
      permissions: permissions([], true),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/order-types') return page(ORDER_TYPES);
        if (req.method === 'GET' && req.path === '/api/v1/orders/o-1') return ok(current);
        if (req.method === 'POST' && req.path === '/api/v1/orders/o-1/confirm') {
          confirmCalls++;
          const body = req.body as { override_credit_limit?: boolean };
          if (!body.override_credit_limit) {
            return fail(409, 'CREDIT_LIMIT_EXCEEDED');
          }
          current = sampleOrder({
            number: 'ORD2627-00099',
            status: 'confirmed',
            version: 2,
          });
          return ok(current);
        }
        return undefined;
      },
    });

    renderApp('/t/acme/bulk/orders/o-1');

    expect(await screen.findByText('Assam Tea 1kg', {}, FIND_OPTS)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Confirm order' }));

    expect(await screen.findByText(/CREDIT_LIMIT_EXCEEDED/i, {}, FIND_OPTS)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Override credit limit & confirm' }));

    await waitFor(() => {
      expect(confirmCalls).toBe(2);
    });
    expect(await screen.findByText('ORD2627-00099', {}, FIND_OPTS)).toBeInTheDocument();
  });

  it('lets a supply reviewer resolve an uncertain supply status (R3)', async () => {
    const user = userEvent.setup();
    let current = sampleOrder({
      number: 'ORD2627-00042',
      status: 'in_progress',
      supply_status: 'uncertain',
      version: 4,
    });

    api = mockAppApi({
      session: authSession(),
      permissions: permissions(['orders.order.view', 'billing.invoice.review']),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/order-types') return page(ORDER_TYPES);
        if (req.method === 'GET' && req.path === '/api/v1/orders/o-1') return ok(current);
        if (req.method === 'POST' && req.path === '/api/v1/orders/o-1/supply-status') {
          current = { ...current, supply_status: 'in_transit', version: 5 };
          return ok(current);
        }
        return undefined;
      },
    });

    renderApp('/t/acme/bulk/orders/o-1');

    await user.click(
      await screen.findByRole('button', { name: 'Resolve supply status' }, FIND_OPTS),
    );
    expect(screen.queryByRole('button', { name: 'Flag uncertain' })).not.toBeInTheDocument();
    await user.type(await screen.findByLabelText('What was confirmed'), 'Driver confirmed on truck');
    await user.click(screen.getByRole('button', { name: 'OK' }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/orders/o-1/supply-status')).toHaveLength(1);
    });
    expect(api.callsTo('POST', '/api/v1/orders/o-1/supply-status')[0]?.body).toEqual({
      supply_status: 'resolved',
      reason: 'Driver confirmed on truck',
      version: 4,
    });
  });

  it('lists and creates custom order types in settings', async () => {
    const user = userEvent.setup();
    const list = [...ORDER_TYPES];
    api = mockAppApi({
      session: authSession(),
      permissions: permissions([], true),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/order-types') return page(list);
        if (req.method === 'POST' && req.path === '/api/v1/order-types') {
          const body = req.body as Record<string, unknown>;
          const created = {
            ...ORDER_TYPES[0],
            id: 'ot-custom',
            key: body.key,
            name: body.name,
            is_system: false,
            stock_deduction_point: body.stock_deduction_point,
            invoice_issuance_point: body.invoice_issuance_point,
          };
          list.push(created as never);
          return ok(created, 201);
        }
        return undefined;
      },
    });

    renderApp('/t/acme/management/settings/order-types');

    expect(await screen.findByText('Delivery Challan', {}, FIND_OPTS)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /New order type/ }));

    await user.type(screen.getByLabelText('Key'), 'van_sale');
    await user.type(screen.getByLabelText('Name'), 'Van Sale');
    await user.click(screen.getByRole('button', { name: 'OK' }));

    expect(await screen.findByText('Van Sale', {}, FIND_OPTS)).toBeInTheDocument();
  });

  it('opens New Order form and renders draft editor', async () => {
    api = mockAppApi({
      session: authSession(),
      permissions: permissions([], true),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/me/branches') return ok([BRANCH]);
        if (req.method === 'GET' && req.path === '/api/v1/order-types') return page(ORDER_TYPES);
        return undefined;
      },
    });

    renderApp('/t/acme/bulk/orders/new');

    expect(
      await screen.findByRole('heading', { name: 'New order' }, FIND_OPTS),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Save draft' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Save & confirm' })).toBeInTheDocument();
  });
});
