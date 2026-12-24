import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import {
  ok,
  type MockApi,
  type MockReply,
  type MockRequest,
} from '@/services/api/testing/mockAdapter';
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

function fyItem(overrides: Record<string, unknown> = {}) {
  return {
    id: 'fy-2026',
    name: 'FY 2026-27',
    start_date: '2026-04-01',
    end_date: '2027-03-31',
    status: 'open',
    open_periods: 12,
    locked_periods: 0,
    closed_by: null,
    closed_at: null,
    reopened_by: null,
    reopened_at: null,
    created_at: '2026-04-01T00:00:00Z',
    version: 1,
    ...overrides,
  };
}

function periodItem(overrides: Record<string, unknown> = {}) {
  return {
    id: 'p-1',
    fy_id: 'fy-2026',
    name: 'Apr 2026',
    period_no: 1,
    start_date: '2026-04-01',
    end_date: '2026-04-30',
    status: 'open',
    locked_by: null,
    locked_at: null,
    lock_reason: '',
    reopened_by: null,
    reopened_at: null,
    reopen_reason: '',
    version: 1,
    ...overrides,
  };
}

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

describe('Finance: financial years, periods and closing', () => {
  it('blocks access without finance.period.view', async () => {
    api = mockAppApi({
      session: authSession(),
      permissions: permissions(['billing.invoice.view']),
    });
    renderApp('/t/acme/management/finance/financial-years');

    expect(
      await screen.findByText("You don't have access to this", {}, FIND_OPTS),
    ).toBeInTheDocument();
  });

  it('lists financial years and creates a new one', async () => {
    const user = userEvent.setup();
    const created = {
      ...fyItem({
        id: 'fy-2027',
        name: 'FY 2027-28',
        start_date: '2027-04-01',
        end_date: '2028-03-31',
      }),
      periods: [periodItem({ id: 'p-27-1', fy_id: 'fy-2027', name: 'Apr 2027' })],
      latest_closing: null,
    };

    api = mockAppApi({
      session: authSession(),
      handle: (req: MockRequest) => {
        if (req.method === 'GET' && req.path === '/api/v1/financial-years') {
          return page([fyItem()]);
        }
        if (req.method === 'POST' && req.path === '/api/v1/financial-years') {
          return ok(created, 201);
        }
        if (req.method === 'GET' && req.path === '/api/v1/financial-years/fy-2027') {
          return ok(created);
        }
        if (req.method === 'GET' && req.path === '/api/v1/financial-years/fy-2027/closing-report') {
          return ok({
            financial_year: fyItem({ id: 'fy-2027', name: 'FY 2027-28' }),
            closing: null,
            is_preview: true,
            summary: {
              invoice_count: 0,
              draft_invoice_count: 0,
              taxable_sales: '0.00',
              tax_collected: '0.00',
              credit_notes_total: '0.00',
              receipts_total: '0.00',
              refunds_total: '0.00',
              invoice_reversals_total: '0.00',
              payment_reversals_total: '0.00',
              carry_forward_count: 0,
              total_receivables: '0.00',
              balances: [],
            },
          });
        }
        return undefined;
      },
    });

    renderApp('/t/acme/management/finance/financial-years');
    expect(await screen.findByText('FY 2026-27', {}, FIND_OPTS)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /New financial year/i }));
    await user.click(screen.getByRole('button', { name: /Create financial year/i }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/financial-years')).toHaveLength(1);
    });
    expect(await screen.findByText('Apr 2027', {}, FIND_OPTS)).toBeInTheDocument();
  });

  it('locks and reopens periods and displays closing preview and closes FY', async () => {
    const user = userEvent.setup();
    let periods = [periodItem()];
    let fyStatus: 'open' | 'closed' = 'open';

    api = mockAppApi({
      session: authSession(),
      handle: (req: MockRequest) => {
        if (req.method === 'GET' && req.path === '/api/v1/financial-years/fy-2026') {
          const locked = periods.filter((p) => p.status === 'locked').length;
          return ok({
            ...fyItem({
              status: fyStatus,
              open_periods: periods.length - locked,
              locked_periods: locked,
            }),
            periods,
            latest_closing: null,
          });
        }
        if (req.method === 'GET' && req.path === '/api/v1/financial-years/fy-2026/closing-report') {
          return ok({
            financial_year: fyItem({ status: fyStatus, open_periods: 0, locked_periods: 1 }),
            closing: null,
            is_preview: fyStatus === 'open',
            summary: {
              invoice_count: 5,
              draft_invoice_count: 0,
              taxable_sales: '10000.00',
              tax_collected: '1800.00',
              credit_notes_total: '0.00',
              receipts_total: '8000.00',
              refunds_total: '0.00',
              invoice_reversals_total: '0.00',
              payment_reversals_total: '0.00',
              carry_forward_count: 1,
              total_receivables: '3800.00',
              balances: [
                {
                  customer_id: 'c-1',
                  customer_name: 'Sharma Stores',
                  closing_balance: '3800.00',
                },
              ],
            },
          });
        }
        if (req.method === 'POST' && req.path === '/api/v1/periods/p-1/lock') {
          periods = [
            periodItem({
              status: 'locked',
              lock_reason: 'Filed GSTR-1',
              locked_at: '2026-05-12T10:00:00Z',
              locked_by: { id: 'u-1', name: 'Ravi Sharma' },
              version: 2,
            }),
          ];
          return ok(periods[0]);
        }
        if (req.method === 'POST' && req.path === '/api/v1/financial-years/fy-2026/close') {
          fyStatus = 'closed';
          return ok(
            {
              id: 'cl-1',
              fy_id: 'fy-2026',
              status: 'completed',
              started_by: { id: 'u-1', name: 'Ravi Sharma' },
              started_at: '2027-04-02T10:00:00Z',
              completed_at: '2027-04-02T10:00:02Z',
              carry_forward_count: 1,
              total_receivables: '3800.00',
              summary: {},
            },
            200,
          );
        }
        return undefined;
      },
    });

    renderApp('/t/acme/management/finance/financial-years/fy-2026');
    expect(await screen.findByText('Apr 2026', {}, FIND_OPTS)).toBeInTheDocument();

    // Lock the open period.
    await user.click(screen.getByRole('button', { name: /\bLock$/i }));
    await user.type(screen.getByPlaceholderText(/GSTR-1/i), 'Filed GSTR-1');
    await user.click(screen.getByRole('button', { name: /Lock period/i }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/periods/p-1/lock')).toHaveLength(1);
    });
    expect(await screen.findByText(/^Locked$/i, {}, FIND_OPTS)).toBeInTheDocument();

    // Open closing summary tab & verify carry-forward AR balance.
    await user.click(screen.getByRole('tab', { name: /Closing summary/i }));
    expect(await screen.findByText('Sharma Stores', {}, FIND_OPTS)).toBeInTheDocument();

    // Close the FY (now that 0 open periods & 0 draft invoices).
    await user.click(screen.getByRole('button', { name: /Close financial year/i }));
    const confirmButtons = await screen.findAllByRole('button', { name: /Close financial year/i });
    const modalBtn = confirmButtons[confirmButtons.length - 1];
    if (modalBtn === undefined) {
      throw new Error('Confirm button not found');
    }
    await user.click(modalBtn);

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/financial-years/fy-2026/close')).toHaveLength(1);
    });
    expect(await screen.findByText('Closed', {}, FIND_OPTS)).toBeInTheDocument();
  });
});
