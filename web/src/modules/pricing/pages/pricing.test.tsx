import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import dayjs from 'dayjs';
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

const GROUP = {
  id: 'pg-1',
  name: 'Wholesale A',
  description: 'Kirana stores',
  customer_count: 3,
  price_count: 0,
  archived_at: null,
  version: 1,
};

const PRODUCT = {
  id: 'p-1',
  name: 'Basmati Rice 5kg',
  category: null,
  brand: null,
  unit: { id: 'u-1', code: 'BAG', decimals_allowed: 0 },
  tax_class: null,
  has_variants: false,
  variant_count: 1,
  default_variant: { id: 'v-1', sku: 'RICE-5', barcode: null, standard_price: '650.00', mrp: null },
  primary_image: null,
  status: 'active',
  archived_at: null,
  updated_at: '2026-12-01T10:00:00Z',
};

const BRANCH = {
  id: 'b-1',
  business_entity_id: 'e-1',
  name: 'Andheri',
  code: 'AND',
  address: {
    line1: '1 Main Rd',
    line2: '',
    city: 'Mumbai',
    state: 'Maharashtra',
    postal_code: '400053',
    country: 'IN',
  },
  state_code: '27',
  timezone: 'Asia/Kolkata',
  phone: null,
  status: 'active',
  is_default: true,
  version: 1,
};

const PRICE_LIST = {
  id: 'pl-1',
  name: 'Diwali offer',
  channel: 'retail',
  priority: 10,
  sequence: 2,
  effective_from: '2026-10-20',
  effective_to: '2026-11-05',
  status: 'active',
  branches: [],
  item_count: 0,
  archived_at: null,
  version: 1,
};

type Handler = (request: MockRequest) => MockReply | undefined;

function pricingApiMock(handle: Handler): MockApi {
  return mockAppApi({
    session: authSession(),
    handle: (request) => {
      const custom = handle(request);
      if (custom !== undefined) {
        return custom;
      }
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/products':
          return page([PRODUCT]);
        case 'GET /api/v1/branches':
          return ok([BRANCH]);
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

async function pickProduct(user: ReturnType<typeof userEvent.setup>, scope: HTMLElement) {
  await user.type(within(scope).getByRole('combobox', { name: 'Product' }), 'rice');
  await user.click(await screen.findByTitle('Basmati Rice 5kg · RICE-5', {}, FIND_OPTS));
}

describe('price group prices', () => {
  it('adds a price with a last day, and explains an overlap', async () => {
    let attempt = 0;
    api = pricingApiMock((request) => {
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/price-groups/pg-1':
          return ok(GROUP);
        case 'GET /api/v1/price-groups/pg-1/prices':
          return page([]);
        case 'POST /api/v1/price-groups/pg-1/prices':
          attempt += 1;
          return attempt === 1
            ? fail(409, 'PRICE_OVERLAP', {
                conflicting_id: 'e-9',
                effective_from: '2027-01-01',
                effective_to: null,
              })
            : ok({}, 201);
        default:
          return undefined;
      }
    });
    const user = userEvent.setup();
    renderApp('/t/acme/management/pricing/price-groups/pg-1');

    expect(await screen.findByRole('heading', { name: 'Wholesale A' }, FIND_OPTS)).toBeVisible();
    expect(await screen.findByText('No prices yet.', {}, FIND_OPTS)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /Add price/ }));
    const dialog = await screen.findByRole('dialog');
    await pickProduct(user, dialog);
    await user.type(within(dialog).getByLabelText(/^Price/), '₹1,250.50');
    const lastDay = within(dialog).getByLabelText(/^Last day/);
    await user.click(lastDay);
    await user.type(lastDay, '31 Mar 2027{Enter}');
    await user.click(within(dialog).getByRole('button', { name: 'Add price' }));

    expect(
      await within(dialog).findByText(/already covers From 1 Jan 2027/, {}, FIND_OPTS),
    ).toBeInTheDocument();
    expect(api.callsTo('POST', '/api/v1/price-groups/pg-1/prices')[0]?.body).toEqual({
      variant_id: 'v-1',
      branch_id: null,
      price: '1250.50',
      effective_from: dayjs().format('YYYY-MM-DD'),
      // The last day is included, so the exclusive end is the day after.
      effective_to: '2027-04-01',
    });
  });
});

describe('price lists', () => {
  it('creates a price list and points a duplicate sequence at its field', async () => {
    api = pricingApiMock((request) => {
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/price-lists':
          return ok([PRICE_LIST]);
        case 'POST /api/v1/price-lists':
          return fail(409, 'DUPLICATE_SEQUENCE');
        default:
          return undefined;
      }
    });
    const user = userEvent.setup();
    renderApp('/t/acme/management/pricing/price-lists');

    expect(await screen.findByRole('link', { name: 'Diwali offer' }, FIND_OPTS)).toBeVisible();
    expect(screen.getByText('20 Oct 2026 – 4 Nov 2026')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /Add price list/ }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText(/^Name/), 'Mumbai counters');
    await user.type(within(dialog).getByLabelText(/^Sequence/), '2');
    await user.click(within(dialog).getByRole('button', { name: 'Create price list' }));

    expect(
      await within(dialog).findByText('Another price list uses this number.', {}, FIND_OPTS),
    ).toBeInTheDocument();
    expect(api.callsTo('POST', '/api/v1/price-lists')[0]?.body).toEqual({
      name: 'Mumbai counters',
      channel: 'all',
      priority: 0,
      sequence: 2,
      effective_from: dayjs().format('YYYY-MM-DD'),
      effective_to: null,
      status: 'active',
      branch_ids: [],
    });
  });
});

describe('price check', () => {
  it('resolves prices for the chosen branch and shows where each comes from', async () => {
    api = pricingApiMock((request) => {
      if (request.method === 'POST' && request.path === '/api/v1/pricing/resolve') {
        return ok([
          {
            variant_id: 'v-1',
            unit_id: 'u-1',
            unit_price: '599.00',
            standard_price: '650.00',
            price_source: 'price_list',
            price_source_ref_id: 'i-1',
            price_source_owner: { id: 'pl-1', name: 'Diwali offer' },
          },
        ]);
      }
      return undefined;
    });
    const user = userEvent.setup();
    renderApp('/t/acme/management/pricing/check');

    await screen.findByRole('heading', { name: 'Price check' }, FIND_OPTS);
    const check = screen.getByRole('button', { name: 'Check prices' });
    expect(check).toBeDisabled();
    await pickProduct(user, document.body);
    await user.click(screen.getByRole('button', { name: /Add item/ }));
    await waitFor(() => {
      expect(check).toBeEnabled();
    });
    await user.click(check);

    expect(await screen.findByRole('link', { name: 'Diwali offer' }, FIND_OPTS)).toHaveAttribute(
      'href',
      '/t/acme/management/pricing/price-lists/pl-1',
    );
    expect(screen.getAllByText('Price list').length).toBeGreaterThan(0);
    expect(api.callsTo('POST', '/api/v1/pricing/resolve')[0]?.body).toEqual({
      branch_id: 'b-1',
      channel: 'retail',
      pricing_date: dayjs().format('YYYY-MM-DD'),
      variant_ids: ['v-1'],
    });
  });
});
