import { screen, waitFor, within } from '@testing-library/react';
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
const SHARMA = { id: 'c-1', name: 'Sharma Stores' };
const MODES = [
  { id: 'm-cash', name: 'Cash', type: 'cash', active: true, position: 0, version: 1 },
  { id: 'm-chq', name: 'Cheque', type: 'cheque', active: true, position: 1, version: 1 },
];

function invoice(overrides: Record<string, unknown> = {}) {
  return {
    id: 'i-1',
    doc_kind: 'tax_invoice',
    channel: 'bulk',
    number: 'INV2627-00010',
    status: 'finalised',
    business_entity_id: 'e-1',
    branch: BRANCH_REF,
    customer: SHARMA,
    customer_name: 'Sharma Stores',
    customer_phone: null,
    customer_gstin: null,
    invoice_date: '2026-11-01',
    due_date: '2026-11-15',
    supplier_gstin: '27AABCT1332L1ZZ',
    supplier_state: '27',
    place_of_supply_state: '27',
    inter_state: false,
    tax_rule_version: 'v1',
    tax_validation_status: 'provisional',
    declaration: '',
    pricing_tax_mode: 'exclusive',
    amount_paid: '500.00',
    amount_credited: '0.00',
    amount_due: '680.00',
    pos_session_id: null,
    counter_status: null,
    payment_status: 'partial',
    notes: '',
    created_by: { id: 'u-1', name: 'Asha' },
    finalised_at: '2026-11-01T10:00:00Z',
    created_at: '2026-11-01T10:00:00Z',
    version: 2,
    discount_total: '0.00',
    subtotal: '1000.00',
    cgst_total: '90.00',
    sgst_total: '90.00',
    igst_total: '0.00',
    cess_total: '0.00',
    tax_total: '180.00',
    round_off: '0.00',
    grand_total: '1180.00',
    ...overrides,
  };
}

const DETAIL = {
  ...invoice(),
  lines: [
    {
      position: 0,
      variant_id: 'v-1',
      sku: 'RICE-25',
      name: 'Basmati Rice 25 kg',
      hsn_code: '1006',
      unit: { id: 'u-1', code: 'BAG' },
      qty: '2.000',
      unit_price: '500.00',
      standard_price: '500.00',
      price_source: 'standard',
      price_source_ref_id: null,
      price_overridden: false,
      discount: '0.00',
      returned_qty: '0.000',
      tax_class_id: null,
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
  payments: [
    {
      payment_id: 'pay-1',
      source: 'receipt',
      number: 'RCT2627-00001',
      payment_mode: { id: 'm-cash', name: 'Cash' },
      amount: '500.00',
      tendered: null,
      change: null,
      reference: '',
      received_on: '2026-11-05',
    },
  ],
  credit_notes: [],
};

function payment(overrides: Record<string, unknown> = {}) {
  return {
    id: 'pay-9',
    source: 'receipt',
    number: 'RCT2627-00009',
    branch: BRANCH_REF,
    customer: SHARMA,
    payment_mode: { id: 'm-chq', name: 'Cheque' },
    amount: '1000.00',
    tendered: null,
    received_on: '2026-12-09',
    reference: 'CHQ 4411',
    notes: '',
    unallocated_amount: '20.00',
    status: 'active',
    created_by: { id: 'u-1', name: 'Asha' },
    created_at: '2026-12-09T10:00:00Z',
    allocations: [
      { invoice: { id: 'i-1', name: 'INV2627-00010' }, amount: '680.00', created_at: '' },
      { invoice: { id: 'i-2', name: 'INV2627-00014' }, amount: '300.00', created_at: '' },
    ],
    ...overrides,
  };
}

type Handler = (request: MockRequest) => MockReply | undefined;

function billingMock(handle: Handler = () => undefined): MockApi {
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
        case 'GET /api/v1/payment-modes':
          return ok(MODES);
        case 'GET /api/v1/invoices':
          return page([
            invoice(),
            invoice({
              id: 'i-2',
              number: 'INV2627-00014',
              invoice_date: '2026-11-20',
              due_date: '2026-12-20',
              amount_paid: '0.00',
              amount_due: '300.00',
              payment_status: 'unpaid',
              grand_total: '300.00',
            }),
          ]);
        case 'GET /api/v1/invoices/i-1':
          return ok(DETAIL);
        default:
          return undefined;
      }
    },
  });
}

const params = (r: MockRequest | undefined) => r?.config.params as Record<string, string>;

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

describe('invoices', () => {
  it('lists invoices, filters overdue ones and opens one with what is due', async () => {
    api = billingMock();
    const user = userEvent.setup();
    renderApp('/t/acme/management/billing/invoices');

    expect(await screen.findByText('INV2627-00014', {}, FIND_OPTS)).toBeVisible();
    expect(screen.getByText(/15 Nov 2026 \(overdue\)/)).toBeVisible();

    await user.click(screen.getByRole('checkbox', { name: 'Overdue only' }));
    await waitFor(() => {
      expect(params(api?.callsTo('GET', '/api/v1/invoices').at(-1))).toMatchObject({
        overdue: 'true',
      });
    });

    await user.click(screen.getByRole('link', { name: 'INV2627-00010' }));
    expect(
      await screen.findByRole('heading', { name: /Tax invoice INV2627-00010/ }, FIND_OPTS),
    ).toBeVisible();
    expect(screen.getAllByText('Basmati Rice 25 kg')[0]).toBeVisible();
    expect(screen.getByText(/Overdue: ₹680\.00 was due by 15 Nov 2026/)).toBeVisible();
    expect(screen.getByRole('link', { name: 'RCT2627-00001' })).toBeVisible();
    expect(screen.getByRole('button', { name: /Record payment/ })).toBeVisible();
  });
});

describe('record payment', () => {
  const NEW =
    '/t/acme/management/billing/payments/new?customer_id=c-1&customer_name=Sharma%20Stores&branch_id=b-1&invoice_id=i-1';

  it('prefills the invoice, applies the rest oldest first and keeps one key per receipt', async () => {
    let attempts = 0;
    api = billingMock((r) => {
      if (r.method === 'POST' && r.path === '/api/v1/payments') {
        attempts += 1;
        if (attempts === 1) {
          return fail(422, 'VALIDATION_FAILED', {
            fields: { 'allocations[1].amount': 'Only ₹250.00 is due on this invoice.' },
          });
        }
        if (attempts === 2) {
          return fail(503, 'SERVICE_UNAVAILABLE');
        }
        return ok(payment(), 201);
      }
      if (r.method === 'GET' && r.path === '/api/v1/payments/pay-9') {
        return ok(payment());
      }
      return undefined;
    });
    const user = userEvent.setup();
    renderApp(NEW);

    // Arriving from the invoice: its amount due is filled and applied to it.
    const amount = await screen.findByLabelText('Amount received', {}, FIND_OPTS);
    await waitFor(() => {
      expect(amount).toHaveValue('680.00');
    });
    expect(screen.getByRole('textbox', { name: 'Apply to INV2627-00010' })).toHaveValue('680.00');
    expect(screen.getByRole('textbox', { name: 'Apply to INV2627-00014' })).toHaveValue('');

    await user.clear(amount);
    await user.type(amount, '1,000');
    await user.click(screen.getByRole('button', { name: 'Apply oldest first' }));
    expect(screen.getByRole('textbox', { name: 'Apply to INV2627-00014' })).toHaveValue('300.00');
    expect(screen.getByText('₹20.00')).toBeVisible(); // kept as advance

    await user.click(screen.getByRole('combobox', { name: 'Mode' }));
    await user.click(await screen.findByTitle('Cheque', {}, FIND_OPTS));
    await user.type(screen.getByLabelText(/^Reference/), 'CHQ 4411');
    await user.click(screen.getByRole('button', { name: 'Record payment' }));

    // The server's per-invoice error lands on that invoice's row.
    expect(
      await screen.findByText('Only ₹250.00 is due on this invoice.', {}, FIND_OPTS),
    ).toBeVisible();
    const first = api.callsTo('POST', '/api/v1/payments')[0];
    expect(first?.body).toMatchObject({
      customer_id: 'c-1',
      branch_id: 'b-1',
      payment_mode_id: 'm-chq',
      amount: '1000',
      reference: 'CHQ 4411',
      allocations: [
        { invoice_id: 'i-1', amount: '680.00' },
        { invoice_id: 'i-2', amount: '300.00' },
      ],
    });

    // Corrected: a new body, so a new key.
    const second = screen.getByRole('textbox', { name: 'Apply to INV2627-00014' });
    await user.clear(second);
    await user.type(second, '250');
    await user.click(screen.getByRole('button', { name: 'Record payment' }));
    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/payments')).toHaveLength(2);
    });
    // Unreachable: sending the same receipt again reuses its key.
    await user.click(await screen.findByRole('button', { name: 'Record payment' }, FIND_OPTS));
    expect(
      await screen.findByRole('heading', { name: /Receipt RCT2627-00009/ }, FIND_OPTS),
    ).toBeVisible();

    const keys = api
      .callsTo('POST', '/api/v1/payments')
      .map((c) => String(c.headers.get('Idempotency-Key')));
    expect(keys).toHaveLength(3);
    expect(keys[1]).not.toBe(keys[0]);
    expect(keys[2]).toBe(keys[1]);
    expect(screen.getByText(/held on the customer's account as an advance/)).toBeVisible();
  });

  it("won't apply more than the amount received", async () => {
    api = billingMock();
    const user = userEvent.setup();
    renderApp(NEW);
    const amount = await screen.findByLabelText('Amount received', {}, FIND_OPTS);
    await waitFor(() => {
      expect(amount).toHaveValue('680.00');
    });
    await user.clear(amount);
    await user.type(amount, '100');
    await user.click(screen.getByRole('combobox', { name: 'Mode' }));
    await user.click(await screen.findByTitle('Cash', {}, FIND_OPTS));
    await user.click(screen.getByRole('button', { name: 'Record payment' }));
    expect(
      (await screen.findAllByText("You can't apply more than the amount received.", {}, FIND_OPTS))
        .length,
    ).toBeGreaterThan(0);
    expect(api.callsTo('POST', '/api/v1/payments')).toHaveLength(0);
  });
});

describe('till sessions', () => {
  it('shows how the count compared and opens the session', async () => {
    const closed = {
      id: 's-1',
      branch: BRANCH_REF,
      opened_by: { id: 'u-1', name: 'Asha' },
      opened_at: '2026-12-08T08:00:00Z',
      opening_float: '1000.00',
      status: 'closed',
      closed_by: { id: 'u-1', name: 'Asha' },
      closed_at: '2026-12-08T20:00:00Z',
      expected_cash: '5000.00',
      counted_cash: '4950.00',
      cash_difference: '-50.00',
      closing_note: 'Coins short',
      version: 2,
    };
    api = billingMock((r) => {
      if (r.method === 'GET' && r.path === '/api/v1/pos/sessions') {
        return page([closed]);
      }
      if (r.method === 'GET' && r.path === '/api/v1/pos/sessions/s-1') {
        return ok({
          ...closed,
          summary: {
            sales_count: 12,
            sales_total: '8000.00',
            discount_total: '0.00',
            on_account_total: '0.00',
            credit_notes_count: 0,
            credit_notes_total: '0.00',
            takings: [
              { payment_mode: { id: 'm-cash', name: 'Cash' }, type: 'cash', amount: '4000.00' },
            ],
            refunds: [],
            expected_cash: '5000.00',
          },
        });
      }
      return undefined;
    });
    const user = userEvent.setup();
    renderApp('/t/acme/management/billing/till-sessions');

    expect(await screen.findByText('Short ₹50.00', {}, FIND_OPTS)).toBeVisible();
    await user.click(screen.getByRole('button', { name: /8 Dec 2026/ }));
    const drawer = (await screen.findByText('Coins short', {}, FIND_OPTS)).closest(
      '.ant-drawer',
    ) as HTMLElement;
    expect(within(drawer).getByText('12 · ₹8,000.00')).toBeInTheDocument();
    expect(
      within(drawer).getByRole('link', { name: 'See the sales in this session' }),
    ).toHaveAttribute('href', '/t/acme/management/billing/invoices?pos_session_id=s-1');
  });
});

describe('payment modes', () => {
  it('lists inactive modes too and adds a new one', async () => {
    api = billingMock((r) => {
      if (r.method === 'GET' && r.path === '/api/v1/payment-modes') {
        return ok([
          ...MODES,
          { id: 'm-old', name: 'Old card', type: 'card', active: false, position: 9, version: 3 },
        ]);
      }
      if (r.method === 'POST' && r.path === '/api/v1/payment-modes') {
        return ok(
          { id: 'm-gp', name: 'Google Pay', type: 'upi', active: true, position: 2, version: 1 },
          201,
        );
      }
      return undefined;
    });
    const user = userEvent.setup();
    renderApp('/t/acme/management/billing/payment-modes');

    expect(await screen.findByText('Old card', {}, FIND_OPTS)).toBeVisible();
    expect(params(api.callsTo('GET', '/api/v1/payment-modes')[0])).toEqual({
      include_inactive: 'true',
    });
    expect(screen.getByText('Inactive')).toBeVisible();

    await user.click(screen.getByRole('button', { name: /Add payment mode/ }));
    const dialog = (
      await screen.findByText('Add payment mode', { selector: '.ant-modal-title' }, FIND_OPTS)
    ).closest('.ant-modal') as HTMLElement;
    await user.type(within(dialog).getByLabelText('Name'), 'Google Pay');
    await user.click(within(dialog).getByRole('combobox', { name: 'Type' }));
    await user.click(await screen.findByTitle('UPI', {}, FIND_OPTS));
    await user.clear(within(dialog).getByLabelText('Order'));
    await user.type(within(dialog).getByLabelText('Order'), '2');
    await user.click(within(dialog).getByRole('button', { name: 'Add' }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/payment-modes')[0]?.body).toEqual({
        name: 'Google Pay',
        type: 'upi',
        active: true,
        position: 2,
      });
    });
  });
});

describe('customer account', () => {
  it('shows the balance, overdue invoices and a running statement', async () => {
    const CUSTOMER = {
      id: 'c-1',
      code: 'C-0001',
      name: 'Sharma Stores',
      legal_name: '',
      type: 'business',
      group: null,
      is_group_billing_account: false,
      price_group: null,
      phone: null,
      email: null,
      gst_registration: 'unregistered',
      gstin: null,
      state_code: null,
      credit_limit: '5000.00',
      credit_days: 15,
      opening_balance: '0.00',
      approval_status: 'approved',
      approval_note: '',
      reviewed_by: null,
      reviewed_at: null,
      status: 'active',
      notes: '',
      archived_at: null,
      created_by: 'user-1',
      created_at: '2026-10-05T10:00:00Z',
      updated_at: '2026-10-05T10:00:00Z',
      version: 1,
      contacts: [],
      addresses: [],
    };
    api = billingMock((r) => {
      switch (`${r.method} ${r.path}`) {
        case 'GET /api/v1/customers/c-1':
          return ok(CUSTOMER);
        case 'GET /api/v1/customers/c-1/account':
          return ok({
            customer: SHARMA,
            opening_balance: '0.00',
            outstanding: '980.00',
            credit_limit: '5000.00',
            credit_days: 15,
            available_credit: '4020.00',
            group: null,
            open_invoices: { count: 2, amount_due: '980.00' },
            overdue_invoices: { count: 1, amount_due: '680.00' },
          });
        case 'GET /api/v1/customers/c-1/ledger':
          return ok({
            customer: SHARMA,
            from: '2026-09-01',
            to: '2026-12-09',
            opening_balance: '0.00',
            entries: [
              {
                id: 'l-1',
                entry_date: '2026-11-01',
                doc_type: 'invoice',
                doc_id: 'i-1',
                doc_number: 'INV2627-00010',
                branch: { id: 'b-1', name: 'Andheri' },
                debit: '1180.00',
                credit: '0.00',
                balance: '1180.00',
              },
              {
                id: 'l-2',
                entry_date: '2026-11-05',
                doc_type: 'payment',
                doc_id: 'pay-1',
                doc_number: 'RCT2627-00001',
                branch: { id: 'b-1', name: 'Andheri' },
                debit: '0.00',
                credit: '500.00',
                balance: '680.00',
              },
            ],
            total_debit: '1180.00',
            total_credit: '500.00',
            closing_balance: '680.00',
          });
        default:
          return undefined;
      }
    });
    renderApp('/t/acme/management/customers/c-1');

    expect(await screen.findByText('Available credit', {}, FIND_OPTS)).toBeVisible();
    expect(screen.getByRole('link', { name: /1 · ₹680\.00/ })).toHaveAttribute(
      'href',
      '/t/acme/management/billing/invoices?customer_id=c-1&overdue=true',
    );
    expect(await screen.findByRole('link', { name: 'RCT2627-00001' }, FIND_OPTS)).toHaveAttribute(
      'href',
      '/t/acme/management/billing/payments/pay-1',
    );
    expect(screen.getByText(/Debits ₹1,180\.00 · Credits ₹500\.00/)).toBeVisible();
    const params = api.callsTo('GET', '/api/v1/customers/c-1/ledger')[0]?.config.params as Record<
      string,
      string
    >;
    expect(Object.keys(params).sort()).toEqual(['from', 'to']);
  });
});
