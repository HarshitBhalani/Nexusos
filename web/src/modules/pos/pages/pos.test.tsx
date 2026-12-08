import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import {
  fail,
  ok,
  type MockApi,
  type MockReply,
  type MockRequest,
} from '@/services/api/testing/mockAdapter';
import { resetAuthStore } from '@/stores/authStore';
import { mockAppApi } from '@/test/appApi';
import { authSession } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';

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
const MODES = [
  { id: 'm-cash', name: 'Cash', type: 'cash', active: true, position: 0, version: 1 },
  { id: 'm-upi', name: 'UPI', type: 'upi', active: true, position: 1, version: 1 },
];
const TEA = {
  id: 'p-1',
  name: 'Masala Chai',
  category: null,
  brand: null,
  unit: { id: 'u-1', code: 'PCS', decimals_allowed: 0 },
  tax_class: null,
  has_variants: false,
  variant_count: 1,
  default_variant: { id: 'v-1', sku: 'CHAI', barcode: '8901', standard_price: '118.00', mrp: null },
  primary_image: null,
  status: 'active',
  archived_at: null,
  updated_at: '2026-12-01T10:00:00Z',
};

const totals = (grand: string) => ({
  discount_total: '0.00',
  subtotal: '200.00',
  cgst_total: '18.00',
  sgst_total: '18.00',
  igst_total: '0.00',
  cess_total: '0.00',
  tax_total: '36.00',
  round_off: '0.00',
  grand_total: grand,
});

const line = (qty: string, returned = '0.00') => ({
  position: 0,
  variant_id: 'v-1',
  sku: 'CHAI',
  name: 'Masala Chai',
  hsn_code: null,
  unit: { id: 'u-1', code: 'PCS' },
  qty,
  unit_price: '118.00',
  standard_price: '118.00',
  price_source: 'standard',
  price_source_ref_id: null,
  price_overridden: false,
  discount: '0.00',
  returned_qty: returned,
  tax_class_id: null,
  tax_rate: '18',
  cess_rate: '0',
  taxable_value: '200.00',
  cgst: '18.00',
  sgst: '18.00',
  igst: '0.00',
  cess: '0.00',
  tax_total: '36.00',
  line_total: '236.00',
});

const QUOTE = {
  doc_kind: 'tax_invoice',
  invoice_date: '2026-12-08',
  pricing_tax_mode: 'inclusive',
  place_of_supply_state: '27',
  inter_state: false,
  declaration: '',
  tax_rule_version: 'v1',
  tax_validation_status: 'validated',
  lines: [line('2.00')],
  ...totals('236.00'),
};

function invoice(overrides: Record<string, unknown> = {}) {
  return {
    id: 'i-1',
    doc_kind: 'tax_invoice',
    channel: 'retail',
    number: 'INV2627-00007',
    status: 'finalised',
    business_entity_id: 'e-1',
    branch: BRANCH_REF,
    customer: null,
    customer_name: '',
    customer_phone: null,
    customer_gstin: null,
    invoice_date: '2026-12-08',
    due_date: null,
    supplier_gstin: '27AABCT1332L1ZZ',
    supplier_state: '27',
    place_of_supply_state: '27',
    inter_state: false,
    tax_rule_version: 'v1',
    tax_validation_status: 'validated',
    declaration: '',
    pricing_tax_mode: 'inclusive',
    amount_paid: '236.00',
    amount_credited: '0.00',
    amount_due: '0.00',
    pos_session_id: 's-1',
    counter_status: null,
    payment_status: 'paid',
    notes: '',
    created_by: { id: 'u-1', name: 'Asha' },
    finalised_at: '2026-12-08T10:00:00Z',
    created_at: '2026-12-08T10:00:00Z',
    version: 1,
    ...totals('236.00'),
    lines: [line('2.00')],
    payments: [
      {
        payment_id: 'pay-1',
        source: 'pos_sale',
        number: null,
        payment_mode: { id: 'm-cash', name: 'Cash' },
        amount: '236.00',
        tendered: '500.00',
        change: '264.00',
        reference: '',
        received_on: '2026-12-08',
      },
    ],
    credit_notes: [],
    ...overrides,
  };
}

const SESSION = {
  id: 's-1',
  branch: BRANCH_REF,
  opened_by: { id: 'u-1', name: 'Asha' },
  opened_at: '2026-12-08T08:00:00Z',
  opening_float: '1000.00',
  status: 'open',
  closed_by: null,
  closed_at: null,
  expected_cash: null,
  counted_cash: null,
  cash_difference: null,
  closing_note: '',
  version: 1,
  summary: {
    sales_count: 0,
    sales_total: '0.00',
    discount_total: '0.00',
    on_account_total: '0.00',
    credit_notes_count: 0,
    credit_notes_total: '0.00',
    takings: [],
    refunds: [],
    expected_cash: '1000.00',
  },
};

type Handler = (request: MockRequest) => MockReply | undefined;

function posMock(handle: Handler, session: unknown = SESSION): MockApi {
  return mockAppApi({
    session: authSession(),
    handle: (request) => {
      const custom = handle(request);
      if (custom !== undefined) {
        return custom;
      }
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/me/branches':
          return ok([BRANCH]);
        case 'GET /api/v1/pos/sessions/current':
          return ok(session);
        case 'GET /api/v1/payment-modes':
          return ok(MODES);
        case 'GET /api/v1/products':
          return page([TEA]);
        case 'POST /api/v1/pos/quote':
          return ok(QUOTE);
        default:
          return undefined;
      }
    },
  });
}

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
  localStorage.clear();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

/** Scans the tea's barcode twice (two units) and opens payment. */
async function ringUpTwoTeas(user: ReturnType<typeof userEvent.setup>) {
  const search = await screen.findByRole('textbox', { name: 'Search items' }, FIND_OPTS);
  await user.type(search, '8901{Enter}');
  expect(await screen.findByText('Masala Chai', {}, FIND_OPTS)).toBeVisible();
  await user.type(search, '8901{Enter}');
  await waitFor(() => {
    expect(screen.getByRole('textbox', { name: 'Quantity of CHAI' })).toHaveValue('2');
  });
  const pay = await screen.findByRole('button', { name: /Pay ₹236\.00/ }, FIND_OPTS);
  await waitFor(() => {
    expect(pay).toBeEnabled();
  });
  await user.click(pay);
  return screen.findByRole('dialog', {}, FIND_OPTS);
}

describe('till', () => {
  it('opens the till with the counted float', async () => {
    let opened = false;
    api = posMock((r) => {
      if (r.method === 'POST' && r.path === '/api/v1/pos/sessions') {
        opened = true;
        return ok(SESSION, 201);
      }
      if (r.method === 'GET' && r.path === '/api/v1/pos/sessions/current') {
        return ok(opened ? SESSION : null);
      }
      return undefined;
    });
    const user = userEvent.setup();
    renderApp('/t/acme/retail/pos');

    await user.type(await screen.findByLabelText('Cash in the drawer', {}, FIND_OPTS), '1,000');
    await user.click(screen.getByRole('button', { name: 'Open till' }));

    expect(await screen.findByRole('textbox', { name: 'Search items' }, FIND_OPTS)).toBeVisible();
    expect(api.callsTo('POST', '/api/v1/pos/sessions')[0]?.body).toEqual({
      branch_id: 'b-1',
      opening_float: '1000',
    });
  });

  it('sells by barcode, gives change and shows the receipt', async () => {
    api = posMock((r) =>
      r.method === 'POST' && r.path === '/api/v1/pos/checkout' ? ok(invoice(), 201) : undefined,
    );
    const user = userEvent.setup();
    renderApp('/t/acme/retail/pos');

    const dialog = await ringUpTwoTeas(user);
    const cash = within(dialog).getByRole('textbox', { name: 'Cash amount' });
    await user.clear(cash);
    await user.type(cash, '500');
    expect(within(dialog).getByText('₹264.00')).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Complete sale' }));

    expect(await screen.findByText('Give change: ₹264.00', {}, FIND_OPTS)).toBeInTheDocument();
    expect(screen.getAllByTestId('receipt')[0]).toHaveTextContent('INV2627-00007');
    const call = api.callsTo('POST', '/api/v1/pos/checkout')[0];
    expect(call?.headers.get('Idempotency-Key')).toMatch(/[0-9a-f-]{36}/);
    expect(call?.body).toMatchObject({
      branch_id: 'b-1',
      customer_id: null,
      lines: [{ variant_id: 'v-1', qty: '2' }],
      payments: [{ payment_mode_id: 'm-cash', amount: '236.00', tendered: '500.00' }],
      expected_total: '236.00',
      send_to_counter: false,
    });
  });

  it('keeps a sale on the device when the server is unreachable and resends it with the same key', async () => {
    let up = false;
    api = posMock((r) => {
      if (r.method === 'POST' && r.path === '/api/v1/pos/checkout') {
        return up ? ok(invoice(), 201) : fail(503, 'SERVICE_UNAVAILABLE');
      }
      return undefined;
    });
    const user = userEvent.setup();
    renderApp('/t/acme/retail/pos');

    const dialog = await ringUpTwoTeas(user);
    await user.click(within(dialog).getByRole('button', { name: 'Complete sale' }));
    expect(
      await screen.findByText('1 sale not yet sent to the server', {}, FIND_OPTS),
    ).toBeVisible();

    up = true;
    fireEvent(window, new Event('online'));
    await waitFor(() => {
      expect(screen.queryByText('1 sale not yet sent to the server')).not.toBeInTheDocument();
    });
    const calls = api.callsTo('POST', '/api/v1/pos/checkout');
    expect(calls.length).toBeGreaterThanOrEqual(2);
    const keys = new Set(calls.map((c) => c.headers.get('Idempotency-Key')));
    expect(keys.size).toBe(1);
  });

  it('asks before selling stock that is not there, then confirms with a new key', async () => {
    api = posMock((r) => {
      if (r.method === 'POST' && r.path === '/api/v1/pos/checkout') {
        const body = r.body as { allow_negative_stock?: boolean };
        return body.allow_negative_stock === true
          ? ok(invoice(), 201)
          : fail(409, 'NEGATIVE_STOCK_WARNING', {
              lines: [{ sku: 'CHAI', name: 'Masala Chai', on_hand: '1', requested: '2' }],
            });
      }
      return undefined;
    });
    const user = userEvent.setup();
    renderApp('/t/acme/retail/pos');

    const dialog = await ringUpTwoTeas(user);
    await user.click(within(dialog).getByRole('button', { name: 'Complete sale' }));
    expect(
      (await screen.findAllByText('Some items are out of stock here', {}, FIND_OPTS)).length,
    ).toBeGreaterThan(0);
    await user.click(screen.getByRole('button', { name: 'Sell anyway' }));

    expect(
      (await screen.findAllByText(/Sale INV2627-00007 complete/, {}, FIND_OPTS)).length,
    ).toBeGreaterThan(0);
    const calls = api.callsTo('POST', '/api/v1/pos/checkout');
    expect(calls).toHaveLength(2);
    expect(calls[1]?.body).toMatchObject({ allow_negative_stock: true });
    expect(calls[0]?.headers.get('Idempotency-Key')).not.toBe(
      calls[1]?.headers.get('Idempotency-Key'),
    );
  });
});

describe('sales and returns', () => {
  it('takes an item back from a walk-in sale and refunds it', async () => {
    api = posMock((r) => {
      switch (`${r.method} ${r.path}`) {
        case 'GET /api/v1/invoices':
          return page([invoice()]);
        case 'GET /api/v1/invoices/i-1':
          return ok(invoice());
        case 'POST /api/v1/invoices/i-1/credit-notes':
          return ok(
            {
              id: 'cn-1',
              number: 'CN2627-00001',
              invoice: { id: 'i-1', name: 'INV2627-00007' },
              branch: BRANCH_REF,
              customer: null,
              pos_session_id: 's-1',
              credit_date: '2026-12-08',
              reason: 'Damaged',
              ...totals('118.00'),
              applied_to_invoice: '0.00',
              refunded: '118.00',
              kept_on_account: '0.00',
              created_by: { id: 'u-1', name: 'Asha' },
              created_at: '2026-12-08T11:00:00Z',
            },
            201,
          );
        default:
          return undefined;
      }
    });
    const user = userEvent.setup();
    renderApp('/t/acme/retail/pos/sales');

    await user.click(await screen.findByRole('button', { name: 'INV2627-00007' }, FIND_OPTS));
    await user.click(await screen.findByRole('button', { name: /Return items/ }, FIND_OPTS));
    const title = await screen.findByText('Return items from INV2627-00007', {}, FIND_OPTS);
    const dialog = title.closest<HTMLElement>('.ant-modal') ?? document.body;
    const qty = within(dialog).getByRole('textbox', { name: 'Return quantity of CHAI' });
    await user.type(qty, '3');
    expect(within(dialog).getByText('At most 2.')).toBeInTheDocument();
    await user.clear(qty);
    await user.type(qty, '1');
    await user.type(within(dialog).getByRole('textbox', { name: 'Reason' }), 'Damaged');
    await user.click(within(dialog).getByRole('button', { name: 'Issue credit note' }));

    expect(await screen.findByText('Pay back now', {}, FIND_OPTS)).toBeInTheDocument();
    const call = api.callsTo('POST', '/api/v1/invoices/i-1/credit-notes')[0];
    expect(call?.headers.get('Idempotency-Key')).toBeTruthy();
    expect(call?.body).toEqual({
      reason: 'Damaged',
      lines: [{ position: 0, qty: '1', restock: true }],
      refund_rest_to: 'm-cash',
    });
    expect(api.callsTo('GET', '/api/v1/invoices')[0]?.config.params).toMatchObject({
      created_by: 'me',
      channel: 'retail',
    });
  });
});

describe('counter board', () => {
  it('moves an order from preparing to ready', async () => {
    api = posMock((r) => {
      switch (`${r.method} ${r.path}`) {
        case 'GET /api/v1/pos/counter-board':
          return ok([
            {
              invoice_id: 'i-1',
              number: 'INV2627-00007',
              customer_name: 'Ravi',
              counter_status: 'preparing',
              grand_total: '236.00',
              items: 2,
              created_at: '2026-12-08T10:00:00Z',
              updated_at: '2026-12-08T10:00:00Z',
            },
          ]);
        case 'POST /api/v1/invoices/i-1/counter-status':
          return ok({});
        default:
          return undefined;
      }
    });
    const user = userEvent.setup();
    renderApp('/t/acme/retail/pos/counter');

    const preparing = await screen.findByRole('list', { name: 'Preparing' }, FIND_OPTS);
    expect(within(preparing).getByText('Ravi')).toBeInTheDocument();
    await user.click(within(preparing).getByRole('button', { name: 'Ready' }));
    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/invoices/i-1/counter-status')[0]?.body).toEqual({
        counter_status: 'ready',
      });
    });
  });
});
