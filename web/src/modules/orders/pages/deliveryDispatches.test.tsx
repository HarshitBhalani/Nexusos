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
const B1_REF = { id: 'b-1', name: 'Andheri', code: 'AND' };
const CUST_REF = { id: 'c-1', name: 'Metro Supermart' };

function sampleDispatch(overrides: Record<string, unknown> = {}) {
  return {
    id: 'd-1',
    number: 'DSP2627-00001',
    branch: B1_REF,
    business_entity_id: 'e-1',
    customer: CUST_REF,
    place_of_supply_state: '27',
    supply_status: 'in_transit',
    stock_posted_at: null,
    invoice_id: 'inv-1',
    invoice_number: 'INV2627-00050',
    notes: '',
    line_count: 1,
    dispatched_by: { id: 'u-1', name: 'Asha' },
    dispatched_at: '2026-12-10T08:00:00Z',
    delivered_by: null,
    delivered_at: null,
    version: 1,
    lines: [
      {
        id: 'dl-1',
        order_id: 'o-1',
        order_number: 'ORD2627-00001',
        order_item_id: 'ol-1',
        variant_id: 'v-tea',
        sku: 'TEA-1KG',
        name: 'Assam Tea 1kg',
        unit: { id: 'un-1', code: 'PCS' },
        qty: '5.00',
      },
    ],
    ...overrides,
  };
}

function sampleStop(overrides: Record<string, unknown> = {}) {
  return {
    id: 'st-1',
    run_id: 'run-1',
    sequence: 1,
    status: 'pending',
    dispatch_id: 'd-1',
    dispatch_number: 'DSP2627-00001',
    dispatch_version: 1,
    supply_status: 'in_transit',
    customer: CUST_REF,
    ship_to: {
      address_id: 'a-1',
      label: 'Shop',
      line1: '10 Market St',
      line2: '',
      city: 'Mumbai',
      state: 'Maharashtra',
      state_code: '27',
      postal_code: '400001',
      country: 'IN',
    },
    order_numbers: ['ORD2627-00001'],
    proof_file_id: null,
    signature_file_id: null,
    cod_expected: '590.00',
    cod_collected: '0.00',
    cod_payment_mode: null,
    cod_payment_id: null,
    invoice_id: 'inv-1',
    invoice_number: 'INV2627-00050',
    invoice_total: '590.00',
    invoice_balance: '590.00',
    notes: '',
    failure_reason: '',
    out_at: null,
    delivered_at: null,
    updated_at: '2026-12-10T08:00:00Z',
    version: 1,
    lines: [
      {
        id: 'dl-1',
        order_id: 'o-1',
        order_number: 'ORD2627-00001',
        order_item_id: 'ol-1',
        variant_id: 'v-tea',
        sku: 'TEA-1KG',
        name: 'Assam Tea 1kg',
        unit: { id: 'un-1', code: 'PCS' },
        qty: '5.00',
      },
    ],
    returns: [],
    ...overrides,
  };
}

function sampleRun(overrides: Record<string, unknown> = {}) {
  return {
    id: 'run-1',
    number: 'RUN2627-00001',
    branch: B1_REF,
    business_entity_id: 'e-1',
    driver: {
      id: 'dr-1',
      membership_id: 'm-1',
      name: 'Ramesh Kumar',
      phone: '+919820011223',
      vehicle_number: 'MH01AB1234',
    },
    run_date: '2026-12-10',
    status: 'planned',
    notes: 'South Mumbai',
    stop_count: 1,
    delivered_count: 0,
    failed_count: 0,
    created_by: { id: 'u-1', name: 'Asha' },
    started_at: null,
    completed_at: null,
    created_at: '2026-12-10T08:00:00Z',
    updated_at: '2026-12-10T08:00:00Z',
    version: 1,
    stops: [sampleStop()],
    ...overrides,
  };
}

describe('dispatches & delivery UI (Phase 6H)', () => {
  let api: MockApi | undefined;

  beforeEach(() => {
    resetAuthStore();
  });

  afterEach(() => {
    api?.restore();
    api = undefined;
  });

  it('lists dispatches and navigates to detail to mark delivered', async () => {
    const user = userEvent.setup();
    let disp = sampleDispatch();
    api = mockAppApi({
      session: authSession(),
      permissions: permissions([], true),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/me/branches') return ok([B1]);
        if (req.method === 'GET' && req.path === '/api/v1/dispatches') return page([disp]);
        if (req.method === 'GET' && req.path === '/api/v1/dispatches/d-1') return ok(disp);
        if (req.method === 'POST' && req.path === '/api/v1/dispatches/d-1/deliver') {
          disp = sampleDispatch({
            supply_status: 'supplied',
            delivered_at: '2026-12-10T11:00:00Z',
            version: 2,
          });
          return ok(disp);
        }
        return undefined;
      },
    });

    renderApp('/t/acme/bulk/dispatches');
    await user.click(await screen.findByText('DSP2627-00001', {}, FIND_OPTS));

    expect(await screen.findByText('Assam Tea 1kg', {}, FIND_OPTS)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Mark delivered' }));
    await user.click(screen.getByRole('button', { name: 'OK' }));

    expect(await screen.findByText('Supplied', {}, FIND_OPTS)).toBeInTheDocument();
  });

  it('shows delivery run stops and toggles daily delivery sheet', async () => {
    const user = userEvent.setup();
    const run = sampleRun();
    api = mockAppApi({
      session: authSession(),
      permissions: permissions([], true),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/delivery-runs/run-1') return ok(run);
        if (req.method === 'GET' && req.path === '/api/v1/delivery-runs/run-1/sheet') {
          return ok({
            run,
            summary: {
              total_stops: 1,
              pending_stops: 1,
              out_stops: 0,
              delivered_stops: 0,
              failed_stops: 0,
              total_cod_expected: '590.00',
              total_cod_collected: '0.00',
              item_totals: [
                {
                  variant_id: 'v-tea',
                  sku: 'TEA-1KG',
                  name: 'Assam Tea 1kg',
                  unit: { id: 'un-1', code: 'PCS' },
                  total_qty: '5.00',
                  delivered_qty: '0.00',
                  returned_qty: '0.00',
                  damaged_qty: '0.00',
                },
              ],
            },
          });
        }
        return undefined;
      },
    });

    renderApp('/t/acme/bulk/delivery-runs/run-1');

    expect(await screen.findByText('Ramesh Kumar', {}, FIND_OPTS)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /Daily sheet/ }));

    expect(await screen.findByText('Daily delivery sheet', {}, FIND_OPTS)).toBeInTheDocument();
    expect(screen.getByText('TEA-1KG')).toBeInTheDocument();
  });

  it('renders My Deliveries mobile view and submits stop delivery with COD & return', async () => {
    const user = userEvent.setup();
    let deliveredPayload: Record<string, unknown> | undefined;
    let stop = sampleStop();

    api = mockAppApi({
      session: authSession(),
      permissions: permissions(['orders.delivery.execute'], false, { branch_ids: [B1.id] }),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/deliveries/mine') {
          return page([
            {
              run_id: 'run-1',
              run_number: 'RUN2627-00001',
              run_date: '2026-12-10',
              run_status: 'in_progress',
              branch: B1_REF,
              stop,
            },
          ]);
        }
        if (req.method === 'GET' && req.path === '/api/v1/payment-modes') {
          return ok([
            { id: 'pm-cash', name: 'Cash', type: 'cash', active: true, position: 0, version: 1 },
          ]);
        }
        if (req.method === 'POST' && req.path === '/api/v1/delivery-stops/st-1/delivered') {
          deliveredPayload = req.body as Record<string, unknown>;
          stop = sampleStop({ status: 'delivered', cod_collected: '590.00', version: 2 });
          return ok(stop);
        }
        return undefined;
      },
    });

    renderApp('/t/acme/bulk/deliveries/mine');

    expect(await screen.findByText('DSP2627-00001', {}, FIND_OPTS)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Deliver' }));

    expect(await screen.findByText(/Complete stop #1/, {}, FIND_OPTS)).toBeInTheDocument();
    await user.type(screen.getByLabelText('Returned qty TEA-1KG'), '1');
    await user.click(screen.getByRole('button', { name: 'OK' }));

    await waitFor(() => {
      expect(deliveredPayload).toBeDefined();
    });
    expect(deliveredPayload?.returns).toEqual([
      { variant_id: 'v-tea', qty: '1', reason: 'returned' },
    ]);
  });

  it('lists and creates drivers', async () => {
    const user = userEvent.setup();
    const list: Record<string, unknown>[] = [];
    api = mockAppApi({
      session: authSession(),
      permissions: permissions([], true),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/me/branches') return ok([B1]);
        if (req.method === 'GET' && req.path === '/api/v1/drivers') return page(list);
        if (req.method === 'GET' && req.path === '/api/v1/members') return ok([]);
        if (req.method === 'POST' && req.path === '/api/v1/drivers') {
          const body = req.body as Record<string, unknown>;
          const created = {
            id: 'dr-1',
            membership_id: null,
            name: body.name,
            phone: body.phone,
            vehicle_number: body.vehicle_number ?? '',
            active: true,
            branches: [B1_REF],
            created_at: '2026-12-10T10:00:00Z',
            updated_at: '2026-12-10T10:00:00Z',
            version: 1,
          };
          list.push(created);
          return ok(created, 201);
        }
        return undefined;
      },
    });

    renderApp('/t/acme/bulk/drivers');

    await user.click(await screen.findByRole('button', { name: /New driver/ }, FIND_OPTS));
    await user.type(screen.getByLabelText('Name'), 'Vikram Singh');
    await user.type(screen.getByLabelText('Phone'), '+919800001111');
    await user.click(screen.getByRole('button', { name: 'OK' }));

    expect(await screen.findByText('Vikram Singh', {}, FIND_OPTS)).toBeInTheDocument();
  });
});
