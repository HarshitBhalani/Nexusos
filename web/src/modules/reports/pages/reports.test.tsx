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

const SALES_REGISTER_DEF = {
  key: 'sales_register',
  name: 'Sales Register',
  category: 'sales',
  description: 'Finalised tax invoices and bills of supply with tax, payment and balance due.',
  permission: 'reports.sales.view',
  branch_scoped: true,
  default_sort: '-invoice_date',
  sorts: ['invoice_date', 'number', 'grand_total', 'amount_due'],
  filters: [
    { key: 'branch_id', label: 'Branch', type: 'branch' },
    { key: 'from', label: 'From date', type: 'date' },
    { key: 'to', label: 'To date', type: 'date' },
    { key: 'channel', label: 'Channel', type: 'enum' },
    { key: 'q', label: 'Search', type: 'search' },
  ],
  columns: [
    { key: 'invoice_date', label: 'Date', type: 'date' },
    { key: 'number', label: 'Invoice #', type: 'string' },
    { key: 'channel', label: 'Channel', type: 'string' },
    { key: 'customer_name', label: 'Customer', type: 'string' },
    { key: 'grand_total', label: 'Total', type: 'money', align: 'right' },
    { key: 'amount_due', label: 'Due', type: 'money', align: 'right' },
  ],
};

const reportPage = (
  rows: Record<string, unknown>[],
  totals: Record<string, unknown>,
): MockReply => ({
  status: 200,
  body: {
    success: true,
    data: {
      report: SALES_REGISTER_DEF,
      rows,
      totals,
    },
    meta: { page: 1, page_size: 25, total: rows.length, total_pages: 1 },
  },
});

const paged = (items: unknown[]): MockReply => ({
  status: 200,
  body: {
    success: true,
    data: items,
    meta: { page: 1, page_size: 25, total: items.length, total_pages: 1 },
  },
});

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

describe('Reports: catalogue, dynamic viewer & exports', () => {
  it('blocks access when user has no report permissions', async () => {
    api = mockAppApi({
      session: authSession(),
      permissions: permissions(['orders.delivery.execute']),
    });
    renderApp('/t/acme/management/reports');

    expect(
      await screen.findByText("You don't have access to this", {}, FIND_OPTS),
    ).toBeInTheDocument();
  });

  it('renders report catalogue and opens a report viewer', async () => {
    const user = userEvent.setup();
    api = mockAppApi({
      session: authSession(),
      handle: (req: MockRequest) => {
        if (req.method === 'GET' && req.path === '/api/v1/reports') {
          return ok([
            SALES_REGISTER_DEF,
            {
              ...SALES_REGISTER_DEF,
              key: 'gst_sales_summary',
              name: 'GST Sales Summary (GSTR-1)',
              category: 'gst',
              description: 'B2B vs B2C supply breakup.',
            },
          ]);
        }
        if (req.method === 'GET' && req.path === '/api/v1/reports/sales_register') {
          return reportPage(
            [
              {
                invoice_date: '2026-12-10',
                number: 'INV-001',
                channel: 'bulk',
                customer_name: 'Star Mart',
                grand_total: '1180.00',
                amount_due: '1180.00',
              },
            ],
            { invoice_count: 1, grand_total: '1180.00', amount_due: '1180.00' },
          );
        }
        if (req.method === 'GET' && req.path === '/api/v1/branches') {
          return paged([]);
        }
        return undefined;
      },
    });

    renderApp('/t/acme/management/reports');
    expect(await screen.findByText('Sales Register', {}, FIND_OPTS)).toBeInTheDocument();
    expect(screen.getByText('GST Sales Summary (GSTR-1)')).toBeInTheDocument();

    await user.click(screen.getByText('Sales Register'));
    expect(await screen.findByText('INV-001', {}, FIND_OPTS)).toBeInTheDocument();
    expect(screen.getByText('Star Mart')).toBeInTheDocument();
  });

  it('exports a report via async job and shows report exports on ExportsPage', async () => {
    const user = userEvent.setup();
    let polls = 0;

    api = mockAppApi({
      session: authSession(),
      handle: (req: MockRequest) => {
        if (req.method === 'GET' && req.path === '/api/v1/reports/sales_register') {
          return reportPage(
            [
              {
                invoice_date: '2026-12-10',
                number: 'INV-002',
                channel: 'retail',
                customer_name: 'Walk-in',
                grand_total: '500.00',
                amount_due: '0.00',
              },
            ],
            { invoice_count: 1, grand_total: '500.00', amount_due: '0.00' },
          );
        }
        if (req.method === 'GET' && req.path === '/api/v1/branches') {
          return paged([]);
        }
        if (req.method === 'POST' && req.path === '/api/v1/reports/sales_register/export') {
          return ok(
            {
              id: 'exp-1',
              kind: 'report',
              format: 'xlsx',
              params: { report_key: 'sales_register' },
              status: 'queued',
              row_count: null,
              error: null,
              file_id: null,
              download: null,
              created_at: '2026-12-12T10:00:00Z',
              completed_at: null,
            },
            202,
          );
        }
        if (req.method === 'GET' && req.path === '/api/v1/exports/exp-1') {
          polls += 1;
          return ok({
            id: 'exp-1',
            kind: 'report',
            format: 'xlsx',
            params: { report_key: 'sales_register' },
            status: 'completed',
            row_count: 1,
            error: null,
            file_id: 'f-1',
            download: {
              url: '/api/v1/files/f-1/download?token=abc',
              expires_at: '2026-12-12T10:05:00Z',
            },
            created_at: '2026-12-12T10:00:00Z',
            completed_at: '2026-12-12T10:00:01Z',
          });
        }
        if (req.method === 'GET' && req.path === '/api/v1/exports') {
          return paged([
            {
              id: 'exp-1',
              kind: 'report',
              format: 'xlsx',
              params: { report_key: 'sales_register' },
              status: 'completed',
              row_count: 1,
              error: null,
              file_id: 'f-1',
              download: null,
              created_at: '2026-12-12T10:00:00Z',
              completed_at: '2026-12-12T10:00:01Z',
            },
          ]);
        }
        return undefined;
      },
    });

    renderApp('/t/acme/management/reports/sales_register');
    expect(await screen.findByText('INV-002', {}, FIND_OPTS)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /\bExport$/i }));
    await user.click(screen.getByRole('button', { name: /Start export/i }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/reports/sales_register/export')).toHaveLength(1);
    });
    expect(
      await screen.findByRole('button', { name: /Download XLSX/i }, FIND_OPTS),
    ).toBeInTheDocument();
    expect(polls).toBeGreaterThanOrEqual(1);

    // Also verify ExportsPage renders 'report' exports without crashing.
    resetAuthStore();
    renderApp('/t/acme/management/data/exports');
    expect(await screen.findByText('Report · sales register', {}, FIND_OPTS)).toBeInTheDocument();
  });
});

describe('Reports: register filters', () => {
  it('filters the stock movement register by movement type', async () => {
    const user = userEvent.setup();
    const def = {
      ...SALES_REGISTER_DEF,
      key: 'stock_movement_register',
      name: 'Stock Movement Register',
      category: 'inventory',
      permission: 'reports.inventory.view',
      default_sort: '-occurred_on',
      sorts: ['occurred_on', 'sku', 'qty'],
      filters: [{ key: 'status', label: 'Movement type', type: 'enum' }],
      columns: [
        { key: 'occurred_on', label: 'Date', type: 'date' },
        { key: 'sku', label: 'SKU', type: 'string' },
        { key: 'movement_type', label: 'Type', type: 'string' },
        { key: 'qty', label: 'Qty', type: 'number', align: 'right' },
      ],
    };
    api = mockAppApi({
      session: authSession(),
      handle: (req: MockRequest) => {
        if (req.method === 'GET' && req.path === '/api/v1/reports/stock_movement_register') {
          return {
            status: 200,
            body: {
              success: true,
              data: {
                report: def,
                rows: [
                  {
                    occurred_on: '2026-12-10',
                    sku: 'TEA-1',
                    movement_type: 'sale_return',
                    qty: '1.00',
                  },
                ],
                totals: { movement_count: 1, qty: '1.00' },
              },
              meta: { page: 1, page_size: 25, total: 1, total_pages: 1 },
            },
          };
        }
        return undefined;
      },
    });

    renderApp('/t/acme/management/reports/stock_movement_register');
    expect(await screen.findByText('TEA-1', {}, FIND_OPTS)).toBeInTheDocument();
    await user.click(screen.getByRole('combobox', { name: 'Movement type' }));
    await user.click(await screen.findByTitle('Sale return', {}, FIND_OPTS));
    await waitFor(() => {
      const calls = api?.callsTo('GET', '/api/v1/reports/stock_movement_register') ?? [];
      expect(
        calls.some(
          (c) => (c.config.params as Record<string, string> | undefined)?.status === 'sale_return',
        ),
      ).toBe(true);
    });
  });
});
