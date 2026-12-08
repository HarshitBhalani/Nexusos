import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import dayjs from 'dayjs';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import {
  fail,
  noContent,
  ok,
  type MockApi,
  type MockReply,
  type MockRequest,
} from '@/services/api/testing/mockAdapter';
import type { MyPermissions } from '@/services/auth/schemas';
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

const ANDHERI = { id: 'b-1', name: 'Andheri', code: 'AND', is_default: true, accessible: true };
const BANDRA = { id: 'b-2', name: 'Bandra', code: 'BAN', is_default: false, accessible: true };

const VARIANT = {
  id: 'v-1',
  sku: 'LADDU-1',
  name: '',
  product_id: 'p-1',
  product_name: 'Besan Laddu',
  unit: { code: 'KG', decimals_allowed: 3 },
};

const PRODUCT = {
  id: 'p-1',
  name: 'Besan Laddu',
  category: null,
  brand: null,
  unit: { id: 'u-1', code: 'KG', decimals_allowed: 3 },
  tax_class: null,
  has_variants: false,
  variant_count: 1,
  default_variant: {
    id: 'v-1',
    sku: 'LADDU-1',
    barcode: null,
    standard_price: '480.00',
    mrp: null,
  },
  primary_image: null,
  status: 'active',
  archived_at: null,
  updated_at: '2026-12-01T10:00:00Z',
};

function level(branch: typeof ANDHERI, onHand: string, reorder: string | null, low: boolean) {
  return {
    branch: { id: branch.id, name: branch.name, code: branch.code },
    variant: VARIANT,
    on_hand: onHand,
    reserved: '0',
    available: onHand,
    reorder_level: reorder,
    low_stock: low,
    updated_at: '2026-12-07T09:00:00Z',
  };
}

function doc(overrides: Record<string, unknown> = {}) {
  return {
    id: 'd-1',
    type: 'damage',
    number: null,
    draft_ref: 'DRAFT-ABC123',
    branch: { id: 'b-1', name: 'Andheri', code: 'AND' },
    to_branch: null,
    document_date: '2026-12-08',
    status: 'draft',
    reason: 'Spoilt in the heat',
    notes: '',
    decision_note: '',
    request: null,
    fulfilment: null,
    line_count: 1,
    lines: [{ id: 'l-1', position: 0, variant: VARIANT, qty: '2.5', direction: 'out', note: '' }],
    created_by: { id: 'u-1', name: 'Asha' },
    created_at: '2026-12-08T08:00:00Z',
    posted_by: null,
    posted_at: null,
    received_by: null,
    received_at: null,
    decided_by: null,
    decided_at: null,
    updated_at: '2026-12-08T08:00:00Z',
    version: 1,
    ...overrides,
  };
}

type Handler = (request: MockRequest) => MockReply | undefined;

function inventoryMock(handle: Handler, perms?: MyPermissions): MockApi {
  return mockAppApi({
    session: authSession(),
    permissions: perms,
    handle: (request) => {
      const custom = handle(request);
      if (custom !== undefined) {
        return custom;
      }
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/me/branches':
          return ok([ANDHERI, BANDRA]);
        case 'GET /api/v1/categories':
          return ok([]);
        case 'GET /api/v1/products':
          return page([PRODUCT]);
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

describe('stock', () => {
  it('opens on the first branch, flags low stock and saves a reorder level', async () => {
    api = inventoryMock((request) => {
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/inventory/stock':
          return page([level(ANDHERI, '1.25', '2', true)]);
        case 'PUT /api/v1/inventory/reorder-levels':
          return noContent();
        default:
          return undefined;
      }
    });
    const user = userEvent.setup();
    renderApp('/t/acme/management/inventory/stock');

    expect(await screen.findByText('Besan Laddu', {}, FIND_OPTS)).toBeVisible();
    // On hand and available.
    expect(screen.getAllByText('1.25 KG')).toHaveLength(2);
    expect(screen.getByText('Low stock', { selector: '.ant-tag' })).toBeInTheDocument();
    const stockCall = api.callsTo('GET', '/api/v1/inventory/stock')[0];
    expect(stockCall?.config.params).toMatchObject({ branch_id: 'b-1' });

    await user.click(screen.getByRole('button', { name: 'Reorder level of LADDU-1' }));
    const dialog = await screen.findByRole('dialog');
    const input = within(dialog).getByLabelText(/Reorder level/);
    await user.clear(input);
    await user.type(input, '5.5');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));

    await waitFor(() => {
      expect(api?.callsTo('PUT', '/api/v1/inventory/reorder-levels')).toHaveLength(1);
    });
    expect(api.callsTo('PUT', '/api/v1/inventory/reorder-levels')[0]?.body).toEqual({
      branch_id: 'b-1',
      items: [{ variant_id: 'v-1', reorder_level: '5.5' }],
    });
  });
});

describe('stock documents', () => {
  it('creates a damage draft with its lines', async () => {
    api = inventoryMock((request) => {
      switch (`${request.method} ${request.path}`) {
        case 'POST /api/v1/stock-documents':
          return ok(doc(), 201);
        case 'GET /api/v1/stock-documents/d-1':
          return ok(doc());
        default:
          return undefined;
      }
    });
    const user = userEvent.setup();
    renderApp('/t/acme/management/inventory/documents/new?type=damage');

    expect(
      await screen.findByRole('heading', { name: 'New damage / wastage' }, FIND_OPTS),
    ).toBeVisible();
    await user.type(await screen.findByLabelText('Reason', {}, FIND_OPTS), 'Spoilt in the heat');
    const line = screen.getByRole('group', { name: 'Line 1' });
    await user.type(within(line).getByRole('combobox', { name: 'Product' }), 'laddu');
    await user.click(await screen.findByTitle('Besan Laddu · LADDU-1', {}, FIND_OPTS));
    await user.type(within(line).getByLabelText('Quantity 1'), '2.5');
    await user.click(screen.getByRole('button', { name: 'Save draft' }));

    expect(
      await screen.findByRole('heading', { name: /Damage \/ wastage DRAFT-ABC123/ }, FIND_OPTS),
    ).toBeVisible();
    expect(api.callsTo('POST', '/api/v1/stock-documents')[0]?.body).toEqual({
      type: 'damage',
      branch_id: 'b-1',
      document_date: dayjs().format('YYYY-MM-DD'),
      reason: 'Spoilt in the heat',
      notes: '',
      lines: [{ variant_id: 'v-1', qty: '2.5', note: '' }],
    });
  });

  it('asks before posting below zero, then posts with confirmation', async () => {
    let posted = false;
    api = inventoryMock((request) => {
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/stock-documents/d-1':
          return ok(
            posted
              ? doc({
                  status: 'posted',
                  number: 'ST2627-00001',
                  posted_by: { id: 'u-1', name: 'Asha' },
                  posted_at: '2026-12-08T09:00:00Z',
                })
              : doc(),
          );
        case 'POST /api/v1/stock-documents/d-1/post': {
          const body = request.body as { allow_negative: boolean };
          if (!body.allow_negative) {
            return fail(409, 'NEGATIVE_STOCK_WARNING', {
              lines: [
                {
                  branch_id: 'b-1',
                  variant_id: 'v-1',
                  sku: 'LADDU-1',
                  name: 'Besan Laddu',
                  on_hand: '1.25',
                  requested: '2.5',
                },
              ],
            });
          }
          posted = true;
          return ok(doc({ status: 'posted', number: 'ST2627-00001' }));
        }
        default:
          return undefined;
      }
    });
    const user = userEvent.setup();
    renderApp('/t/acme/management/inventory/documents/d-1');

    await user.click(await screen.findByRole('button', { name: 'Post' }, FIND_OPTS));
    const confirm = await screen.findByRole('dialog');
    await user.click(within(confirm).getByRole('button', { name: 'Post' }));

    const title = await screen.findByText('Some items will go below zero', {}, FIND_OPTS);
    const warning = title.closest<HTMLElement>('[role="dialog"]') ?? document.body;
    expect(within(warning).getByText('Besan Laddu (LADDU-1)')).toBeInTheDocument();
    await user.click(within(warning).getByRole('button', { name: 'Post anyway' }));

    expect(await screen.findByText('ST2627-00001', {}, FIND_OPTS)).toBeVisible();
    expect(screen.getByText('Posted', { selector: '.ant-tag' })).toBeInTheDocument();
    expect(api.callsTo('POST', '/api/v1/stock-documents/d-1/post').map((c) => c.body)).toEqual([
      { allow_negative: false },
      { allow_negative: true },
    ]);
    expect(screen.queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument();
  });

  it("shows a request's answer buttons only to the supplying branch", async () => {
    const request = doc({
      type: 'request',
      status: 'submitted',
      number: 'ST2627-00004',
      branch: { id: 'b-1', name: 'Andheri', code: 'AND' },
      to_branch: { id: 'b-2', name: 'Bandra', code: 'BAN' },
      lines: [{ id: 'l-1', position: 0, variant: VARIANT, qty: '10', direction: 'in', note: '' }],
    });
    const keys = ['inventory.stock.view', 'inventory.document.manage', 'inventory.document.post'];
    api = inventoryMock(
      (r) =>
        r.method === 'GET' && r.path === '/api/v1/stock-documents/d-1' ? ok(request) : undefined,
      permissions(keys, false, { all_branches: false, branch_ids: ['b-1'] }),
    );
    renderApp('/t/acme/management/inventory/documents/d-1');

    expect(
      await screen.findByRole('button', { name: 'Withdraw request' }, FIND_OPTS),
    ).toBeVisible();
    expect(screen.getByText('Asked from')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Send stock' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Decline' })).not.toBeInTheDocument();
  });

  it('answers a request with a transfer draft', async () => {
    const request = doc({
      type: 'request',
      status: 'submitted',
      number: 'ST2627-00004',
      to_branch: { id: 'b-2', name: 'Bandra', code: 'BAN' },
    });
    const transfer = doc({
      id: 'd-2',
      type: 'transfer',
      draft_ref: 'DRAFT-XYZ789',
      branch: { id: 'b-2', name: 'Bandra', code: 'BAN' },
      to_branch: { id: 'b-1', name: 'Andheri', code: 'AND' },
      request: { id: 'd-1', number: 'ST2627-00004', status: 'fulfilled' },
    });
    api = inventoryMock((r) => {
      switch (`${r.method} ${r.path}`) {
        case 'GET /api/v1/stock-documents/d-1':
          return ok(request);
        case 'POST /api/v1/stock-documents/d-1/fulfil':
          return ok(transfer, 201);
        case 'GET /api/v1/stock-documents/d-2':
          return ok(transfer);
        default:
          return undefined;
      }
    });
    const user = userEvent.setup();
    renderApp('/t/acme/management/inventory/documents/d-1');

    await user.click(await screen.findByRole('button', { name: 'Send stock' }, FIND_OPTS));
    await user.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Send stock' }),
    );

    expect(
      await screen.findByRole('heading', { name: /Transfer DRAFT-XYZ789/ }, FIND_OPTS),
    ).toBeVisible();
    expect(screen.getByRole('link', { name: 'ST2627-00004' })).toHaveAttribute(
      'href',
      '/t/acme/management/inventory/documents/d-1',
    );
    expect(screen.getByRole('button', { name: 'Dispatch' })).toBeVisible();
  });
});
