import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { ok, type MockApi, type MockReply } from '@/services/api/testing/mockAdapter';
import { resetAuthStore } from '@/stores/authStore';
import { mockAppApi } from '@/test/appApi';
import { authSession, permissions } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';

const page = (items: unknown[]): MockReply => ({
  status: 200,
  body: {
    success: true,
    data: items,
    meta: { page: 1, page_size: 25, total: items.length, total_pages: 1 },
  },
});

const B1 = { id: 'b-1', name: 'Andheri', code: 'AND', is_default: true, accessible: true };
const B2 = { id: 'b-2', name: 'Borivali', code: 'BOR', is_default: false, accessible: true };
const B1_REF = { id: 'b-1', name: 'Andheri', code: 'AND' };
const B2_REF = { id: 'b-2', name: 'Borivali', code: 'BOR' };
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

function sampleQuotation(overrides: Record<string, unknown> = {}) {
  return {
    id: 'q-1',
    number: 'QT2627-00004',
    draft_ref: 'DRAFT-000001',
    branch: B1_REF,
    customer: CUST_REF,
    customer_name: 'Metro Supermart',
    customer_phone: null,
    ship_to: null,
    quotation_date: '2026-12-10',
    valid_until: '2026-12-24',
    expires_at: '2026-12-24T23:59:59Z',
    status: 'sent',
    expired: false,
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
    notes: 'Festival quote',
    line_count: 1,
    created_by: { id: 'u-1', name: 'Asha' },
    created_at: '2026-12-10T09:00:00Z',
    sent_by: { id: 'u-1', name: 'Asha' },
    sent_at: '2026-12-10T10:00:00Z',
    decided_by: null,
    decided_at: null,
    decision_note: '',
    converted_order_id: null,
    converted_order_number: null,
    updated_at: '2026-12-10T10:00:00Z',
    version: 2,
    lines: [
      {
        id: 'ql-1',
        position: 1,
        variant_id: 'v-tea',
        sku: 'TEA-1KG',
        name: 'Assam Tea 1kg',
        hsn_code: '0902',
        unit: { id: 'un-1', code: 'PCS' },
        qty: '10.0000',
        unit_price: '100.00',
        standard_price: '100.00',
        price_source: 'price_list',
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
      },
    ],
    history: [],
    ...overrides,
  };
}

function sampleOrderSummary(id = 'o-conv') {
  return {
    id,
    number: null,
    draft_ref: 'DRAFT-CONV01',
    type: { id: 'ot-dc', key: 'dc', name: 'Delivery Challan' },
    branch: B1_REF,
    customer: CUST_REF,
    customer_name: 'Metro Supermart',
    customer_phone: null,
    ship_to: null,
    order_date: '2026-12-10',
    required_by_at: null,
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
    notes: '',
    line_count: 1,
    quotation_id: 'q-1',
    quotation_number: 'QT2627-00004',
    created_by: { id: 'u-1', name: 'Asha' },
    created_at: '2026-12-10T11:00:00Z',
    confirmed_by: null,
    confirmed_at: null,
    cancelled_by: null,
    cancelled_at: null,
    cancel_reason: '',
    updated_at: '2026-12-10T11:00:00Z',
    version: 1,
    lines: [],
    history: [],
  };
}

describe('quotations & transfers UI (Phase 6G)', () => {
  let api: MockApi | undefined;

  beforeEach(() => {
    resetAuthStore();
  });

  afterEach(() => {
    api?.restore();
    api = undefined;
  });

  it('lists quotations and highlights expired quotes', async () => {
    const q1 = sampleQuotation({ expired: true });
    api = mockAppApi({
      session: authSession(),
      permissions: permissions([], true),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/me/branches') return ok([B1]);
        if (req.method === 'GET' && req.path === '/api/v1/quotations') return page([q1]);
        return undefined;
      },
    });

    renderApp('/t/acme/bulk/quotations');

    expect(await screen.findByText('QT2627-00004', {}, FIND_OPTS)).toBeInTheDocument();
    expect(screen.getByText('Expired')).toBeInTheDocument();
  });

  it('approves a sent quotation and converts it to a draft order', async () => {
    const user = userEvent.setup();
    let current = sampleQuotation({ status: 'sent', version: 2 });
    const convertedOrder = sampleOrderSummary('o-conv');

    api = mockAppApi({
      session: authSession(),
      permissions: permissions([], true),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/quotations/q-1') return ok(current);
        if (req.method === 'POST' && req.path === '/api/v1/quotations/q-1/approve') {
          current = sampleQuotation({ status: 'approved', version: 3 });
          return ok(current);
        }
        if (req.method === 'GET' && req.path === '/api/v1/order-types') return page(ORDER_TYPES);
        if (req.method === 'GET' && req.path === '/api/v1/customers/c-1') {
          return ok({
            id: 'c-1',
            name: 'Metro Supermart',
            code: 'C1',
            customer_type: 'business',
            status: 'active',
            approval_status: 'approved',
            credit_limit: '50000',
            credit_days: 30,
            gst_registration: 'registered',
            gstin: null,
            pan: null,
            phone: null,
            email: null,
            opening_balance: '0.00',
            group: null,
            price_group: null,
            notes: '',
            contacts: [],
            addresses: [],
            updated_at: '2026-12-01T00:00:00Z',
            version: 1,
          });
        }
        if (req.method === 'POST' && req.path === '/api/v1/quotations/q-1/convert') {
          return ok(convertedOrder, 201);
        }
        if (req.method === 'GET' && req.path === '/api/v1/orders/o-conv') return ok(convertedOrder);
        if (req.method === 'GET' && req.path === '/api/v1/orders/o-conv/transfers') return ok([]);
        if (req.method === 'GET' && req.path === '/api/v1/me/branches') return ok([B1]);
        return undefined;
      },
    });

    const router = renderApp('/t/acme/bulk/quotations/q-1');

    expect(await screen.findByText('Assam Tea 1kg', {}, FIND_OPTS)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Approve' }));

    await user.click(await screen.findByRole('button', { name: 'Convert to order' }, FIND_OPTS));
    await user.click(screen.getByLabelText('Order type'));
    await user.click(await screen.findByText('Delivery Challan', {}, FIND_OPTS));
    await user.click(screen.getByRole('button', { name: 'OK' }));

    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/t/acme/bulk/orders/o-conv');
    });
  });

  it('lists branch transfers and accepts an incoming request', async () => {
    const user = userEvent.setup();
    let accepted = false;
    const transfer = () => ({
      id: 'tr-1',
      order_id: 'o-1',
      order_number: 'ORD2627-00010',
      order_status: 'confirmed',
      from_branch: B1_REF,
      to_branch: B2_REF,
      status: accepted ? 'accepted' : 'requested',
      reason: 'Closer warehouse stock',
      decision_note: '',
      requested_by: { id: 'u-1', name: 'Asha' },
      requested_at: '2026-12-10T10:00:00Z',
      decided_by: accepted ? { id: 'u-2', name: 'Ravi' } : null,
      decided_at: accepted ? '2026-12-10T11:00:00Z' : null,
      updated_at: '2026-12-10T10:00:00Z',
      version: accepted ? 2 : 1,
    });

    api = mockAppApi({
      session: authSession(),
      permissions: permissions([], true),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/me/branches') return ok([B1, B2]);
        if (req.method === 'GET' && req.path === '/api/v1/transfers') return page([transfer()]);
        if (req.method === 'POST' && req.path === '/api/v1/transfers/tr-1/accept') {
          accepted = true;
          return ok(transfer());
        }
        return undefined;
      },
    });

    renderApp('/t/acme/bulk/transfers');

    expect(await screen.findByText('ORD2627-00010', {}, FIND_OPTS)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Accept' }));

    await waitFor(() => {
      expect(accepted).toBe(true);
    });
  });
});
