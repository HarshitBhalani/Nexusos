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
  { id: 'm-upi', name: 'UPI', type: 'upi', active: true, position: 1, version: 1 },
];

function invoice(overrides: Record<string, unknown> = {}) {
  return {
    id: 'i-1',
    doc_kind: 'tax_invoice',
    channel: 'bulk',
    number: null,
    draft_ref: 'DRAFT-00001234',
    status: 'draft',
    business_entity_id: 'e-1',
    branch: BRANCH_REF,
    customer: SHARMA,
    customer_name: 'Sharma Stores',
    customer_phone: null,
    customer_gstin: null,
    invoice_date: '2026-12-10',
    due_date: '2026-12-24',
    supplier_gstin: '27AABCT1332L1ZZ',
    supplier_state: '27',
    place_of_supply_state: '27',
    inter_state: false,
    tax_rule_version: 'v1',
    tax_validation_status: 'provisional',
    declaration: '',
    pricing_tax_mode: 'exclusive',
    amount_paid: '0.00',
    amount_credited: '0.00',
    amount_due: '1180.00',
    pos_session_id: null,
    counter_status: null,
    payment_status: 'unpaid',
    notes: '',
    created_by: { id: 'u-1', name: 'Asha' },
    finalised_at: null,
    created_at: '2026-12-10T10:00:00Z',
    version: 1,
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

function invoiceDetail(overrides: Record<string, unknown> = {}) {
  return {
    ...invoice(overrides),
    lines: [],
    payments: [],
    credit_notes: [],
  };
}

function receipt(overrides: Record<string, unknown> = {}) {
  return {
    id: 'pay-9',
    source: 'receipt',
    number: 'RCT2627-00009',
    branch: BRANCH_REF,
    customer: SHARMA,
    payment_mode: { id: 'm-upi', name: 'UPI' },
    amount: '1000.00',
    tendered: null,
    received_on: '2026-12-10',
    reference: 'UTR-991',
    notes: '',
    unallocated_amount: '400.00',
    status: 'recorded',
    created_by: { id: 'u-1', name: 'Asha' },
    created_at: '2026-12-10T10:00:00Z',
    version: 2,
    allocations: [
      { invoice: { id: 'i-2', name: 'INV2627-00014' }, amount: '600.00', created_at: '' },
    ],
    ...overrides,
  };
}

function setupMock(handle: (req: MockRequest) => MockReply | undefined): MockApi {
  return mockAppApi({
    session: authSession(),
    handle: (req) => {
      const custom = handle(req);
      if (custom !== undefined) {
        return custom;
      }
      switch (`${req.method} ${req.path}`) {
        case 'GET /api/v1/me/branches':
          return ok([BRANCH]);
        case 'GET /api/v1/payment-modes':
          return ok(MODES);
        default:
          return undefined;
      }
    },
  });
}

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

describe('advanced billing & receivables UI', () => {
  it('points to browser print when the server cannot make PDFs', async () => {
    const user = userEvent.setup();
    const fin = invoiceDetail({
      number: 'INV2627-00031',
      status: 'finalised',
      finalised_at: '2026-12-10T10:15:00Z',
      version: 2,
    });
    api = setupMock((req) => {
      if (req.method === 'GET' && req.path === '/api/v1/invoices/i-1') {
        return ok(fin);
      }
      if (req.method === 'GET' && req.path.startsWith('/api/v1/print/render/')) {
        return { status: 200, body: '<html><body>INV2627-00031</body></html>' };
      }
      if (req.method === 'GET' && req.path.startsWith('/api/v1/print/pdf/')) {
        return fail(503, 'PDF_UNAVAILABLE');
      }
      if (req.method === 'GET' && req.path === '/api/v1/print-templates') {
        return ok([]);
      }
      return undefined;
    });

    renderApp('/t/acme/management/billing/invoices/i-1');
    await user.click(
      await screen.findByRole('button', { name: /PDF \/ Print preview/i }, FIND_OPTS),
    );
    await user.click(await screen.findByRole('button', { name: /Download PDF/i }));
    expect(
      await screen.findByText(/PDF download is not available on this server/i, undefined, FIND_OPTS),
    ).toBeInTheDocument();
  });

  it('finalises a draft invoice and requests cancellation', async () => {
    const user = userEvent.setup();
    const draft = invoiceDetail();
    const fin = invoiceDetail({
      number: 'INV2627-00025',
      status: 'finalised',
      finalised_at: '2026-12-10T10:15:00Z',
      version: 2,
    });
    let current = draft;
    api = setupMock((req) => {
      if (req.method === 'GET' && req.path === '/api/v1/invoices/i-1') {
        return ok(current);
      }
      if (req.method === 'POST' && req.path === '/api/v1/invoices/i-1/finalise') {
        current = fin;
        return ok(fin);
      }
      if (req.method === 'POST' && req.path === '/api/v1/invoices/i-1/cancel') {
        return {
          status: 201,
          body: {
            success: true,
            data: {
              id: 'cxl-1',
              invoice_id: 'i-1',
              invoice_number: 'INV2627-00025',
              channel: 'bulk',
              branch: BRANCH_REF,
              customer: SHARMA,
              customer_name: 'Sharma Stores',
              grand_total: '1180.00',
              reason: 'Order cancelled',
              status: 'requested',
              supply_facts_confirmed: null,
              decision_note: '',
              requested_by: { id: 'u-1', name: 'Asha' },
              requested_at: '2026-12-10T10:20:00Z',
              reviewed_by: null,
              reviewed_at: null,
              approved_by: null,
              approved_at: null,
              reversal_ledger_entry_id: null,
              completed_at: null,
              updated_at: '2026-12-10T10:20:00Z',
              version: 1,
            },
          },
        };
      }
      if (req.method === 'GET' && req.path === '/api/v1/invoice-cancellations') {
        return page([]);
      }
      return undefined;
    });

    renderApp('/t/acme/management/billing/invoices/i-1');
    expect(
      await screen.findByText(/Draft invoice — no official invoice number/i, undefined, FIND_OPTS),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Finalise$/i }));
    const finDialog = await screen.findByRole('dialog');
    await user.click(within(finDialog).getByRole('button', { name: /Finalise invoice$/i }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/invoices/i-1/finalise')).toHaveLength(1);
    });
    expect(await screen.findByRole('heading', { name: /INV2627-00025/i })).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Cancel invoice/i }));
    const cxlDialog = await screen.findByRole('dialog');
    await user.type(within(cxlDialog).getByRole('textbox'), 'Order cancelled');
    await user.click(within(cxlDialog).getByRole('button', { name: /Request cancellation/i }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/invoices/i-1/cancel')).toHaveLength(1);
    });
  });

  it('reviews supply facts and approves an invoice cancellation', async () => {
    const user = userEvent.setup();
    const row = {
      id: 'cxl-2',
      invoice_id: 'i-9',
      invoice_number: 'INV2627-00090',
      channel: 'bulk',
      branch: BRANCH_REF,
      customer: SHARMA,
      customer_name: 'Sharma Stores',
      grand_total: '500.00',
      reason: 'Customer returned goods',
      status: 'review_required',
      supply_facts_confirmed: null,
      decision_note: '',
      requested_by: { id: 'u-1', name: 'Asha' },
      requested_at: '2026-12-10T09:00:00Z',
      reviewed_by: null,
      reviewed_at: null,
      approved_by: null,
      approved_at: null,
      reversal_ledger_entry_id: null,
      completed_at: null,
      updated_at: '2026-12-10T09:00:00Z',
      version: 1,
    };
    let current = row;
    api = setupMock((req) => {
      if (req.method === 'GET' && req.path === '/api/v1/invoice-cancellations') {
        return page([current]);
      }
      if (req.method === 'POST' && req.path === '/api/v1/invoice-cancellations/cxl-2/review') {
        current = { ...current, status: 'requested', version: 2 };
        return ok(current);
      }
      if (req.method === 'POST' && req.path === '/api/v1/invoice-cancellations/cxl-2/approve') {
        current = { ...current, status: 'completed', version: 3 };
        return ok(current);
      }
      return undefined;
    });

    renderApp('/t/acme/management/billing/cancellations');
    expect(await screen.findByText('INV2627-00090', undefined, FIND_OPTS)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Review/i }));
    const reviewDlg = await screen.findByRole('dialog');
    // A supply outcome must be chosen before the review can be confirmed.
    expect(within(reviewDlg).getByRole('button', { name: /Confirm review/i })).toBeDisabled();
    await user.click(within(reviewDlg).getByLabelText(/Not supplied/i));
    await user.click(within(reviewDlg).getByRole('button', { name: /Confirm review/i }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/invoice-cancellations/cxl-2/review')).toHaveLength(1);
    });
    expect(api.callsTo('POST', '/api/v1/invoice-cancellations/cxl-2/review')[0]?.body).toEqual({
      version: 1,
      decision_note: '',
      supply_facts_confirmed: { supply_status: 'not_supplied', goods_recovered: true },
    });
    expect(await screen.findByRole('button', { name: /Approve/i })).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Approve/i }));
    const appDlg = await screen.findByRole('dialog');
    await user.click(within(appDlg).getByRole('button', { name: /Approve & cancel invoice/i }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/invoice-cancellations/cxl-2/approve')).toHaveLength(1);
    });
  });

  it('allocates an unallocated receipt and reconciles it from payment detail', async () => {
    const user = userEvent.setup();
    let currentPay = receipt();
    api = setupMock((req) => {
      if (req.method === 'GET' && req.path === '/api/v1/payments/pay-9') {
        return ok(currentPay);
      }
      if (req.method === 'GET' && req.path === '/api/v1/invoices') {
        return page([
          invoice({
            id: 'i-open',
            number: 'INV2627-00031',
            status: 'finalised',
            amount_due: '350.00',
          }),
        ]);
      }
      if (req.method === 'POST' && req.path === '/api/v1/payments/pay-9/allocate') {
        currentPay = receipt({ unallocated_amount: '50.00', version: 3 });
        return ok(currentPay);
      }
      if (req.method === 'POST' && req.path === '/api/v1/payments/reconcile') {
        currentPay = receipt({
          unallocated_amount: '50.00',
          status: 'reconciled',
          reconcile_reference: 'STMT-DEC',
          reconciled_at: '2026-12-10T11:00:00Z',
          version: 4,
        });
        return ok({ payments: [currentPay] });
      }
      return undefined;
    });

    renderApp('/t/acme/management/billing/payments/pay-9');
    expect(await screen.findByText(/RCT2627-00009/, undefined, FIND_OPTS)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Allocate to invoices/i }));
    const allocDlg = await screen.findByRole('dialog');
    expect(await within(allocDlg).findByText('INV2627-00031')).toBeInTheDocument();
    await user.click(within(allocDlg).getByRole('button', { name: /Fill oldest first/i }));
    await user.click(screen.getByRole('button', { name: /Allocate$/i }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/payments/pay-9/allocate')).toHaveLength(1);
    });

    await user.click(screen.getByRole('button', { name: /Reconcile$/i }));
    const recDlg = await screen.findByRole('dialog');
    await user.type(within(recDlg).getByRole('textbox'), 'STMT-DEC');
    await user.click(within(recDlg).getByRole('button', { name: /Confirm reconciliation/i }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/payments/reconcile')).toHaveLength(1);
    });
  });

  it('lists refunds and displays AR ageing report with customer drill-down', async () => {
    const user = userEvent.setup();
    api = setupMock((req) => {
      if (req.method === 'GET' && req.path === '/api/v1/refunds') {
        return page([
          {
            id: 'rf-1',
            credit_note_id: null,
            payment: { id: 'pay-9', name: 'RCT2627-00009' },
            branch: BRANCH_REF,
            customer: SHARMA,
            payment_mode: { id: 'm-upi', name: 'UPI' },
            amount: '250.00',
            refund_date: '2026-12-10',
            reference: 'NEFT-88',
            reason: 'Excess receipt refund',
            created_by: { id: 'u-1', name: 'Asha' },
            created_at: '2026-12-10T10:00:00Z',
          },
        ]);
      }
      if (req.method === 'GET' && req.path === '/api/v1/receivables/ageing') {
        return {
          status: 200,
          body: {
            success: true,
            data: {
              as_of: '2026-12-10',
              totals: {
                current: '100.00',
                days_1_30: '200.00',
                days_31_60: '500.00',
                days_61_90: '0.00',
                days_90_plus: '0.00',
                total_due: '800.00',
              },
              customers: [
                {
                  customer: SHARMA,
                  group: null,
                  invoice_count: 2,
                  current: '100.00',
                  days_1_30: '200.00',
                  days_31_60: '500.00',
                  days_61_90: '0.00',
                  days_90_plus: '0.00',
                  total_due: '800.00',
                  opening_balance: '0.00',
                  unallocated_payments: '50.00',
                  outstanding: '750.00',
                },
              ],
            },
            meta: { page: 1, page_size: 25, total: 1, total_pages: 1 },
          },
        };
      }
      if (req.method === 'GET' && req.path === '/api/v1/customers/c-1/ageing') {
        return ok({
          as_of: '2026-12-10',
          summary: {
            customer: SHARMA,
            group: null,
            invoice_count: 2,
            current: '100.00',
            days_1_30: '200.00',
            days_31_60: '500.00',
            days_61_90: '0.00',
            days_90_plus: '0.00',
            total_due: '800.00',
            opening_balance: '0.00',
            unallocated_payments: '50.00',
            outstanding: '750.00',
          },
          invoices: [
            {
              id: 'i-2',
              number: 'INV2627-00014',
              branch: BRANCH_REF,
              invoice_date: '2026-10-15',
              due_date: '2026-10-25',
              days_past_due: 46,
              bucket: 'days_31_60',
              grand_total: '500.00',
              amount_due: '500.00',
            },
          ],
        });
      }
      return undefined;
    });

    renderApp('/t/acme/management/billing/refunds');
    expect(
      await screen.findByText('Excess receipt refund', undefined, FIND_OPTS),
    ).toBeInTheDocument();

    renderApp('/t/acme/management/billing/ageing');
    expect(
      await screen.findByRole('button', { name: /Invoices \(2\)/i }, FIND_OPTS),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /Invoices \(2\)/i }));
    expect(await screen.findByText('INV2627-00014')).toBeInTheDocument();
  });
});
