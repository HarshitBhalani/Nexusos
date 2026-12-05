import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { fail, ok, type MockApi, type MockReply } from '@/services/api/testing/mockAdapter';
import { resetAuthStore } from '@/stores/authStore';
import { mockAppApi } from '@/test/appApi';
import { authSession } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';

const PRODUCT = {
  id: 'p-1',
  name: 'Masala Chai 250g',
  category: { id: 'c-1', name: 'Tea' },
  brand: null,
  unit: { id: 'u-1', code: 'PCS', decimals_allowed: 0 },
  tax_class: null,
  has_variants: false,
  variant_count: 1,
  default_variant: {
    id: 'v-1',
    sku: 'CHAI-250',
    barcode: null,
    standard_price: '120.50',
    mrp: null,
  },
  primary_image: null,
  status: 'active',
  archived_at: null,
  updated_at: '2026-12-01T10:00:00Z',
};

const page = (items: unknown[], total = items.length): MockReply => ({
  status: 200,
  body: {
    success: true,
    data: items,
    meta: { page: 1, page_size: 25, total, total_pages: Math.max(1, Math.ceil(total / 25)) },
  },
});

const PREFS_PATH = '/api/v1/me/tables/catalog.products';
const emptyPrefs = {
  table_key: 'catalog.products',
  columns: [],
  saved_views: [],
  updated_at: null,
};

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

function productsApi(products: () => MockReply = () => page([PRODUCT])): MockApi {
  return mockAppApi({
    session: authSession(),
    handle: (request) => {
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/products':
          return products();
        case 'GET /api/v1/categories':
        case 'GET /api/v1/brands':
        case 'GET /api/v1/units':
        case 'GET /api/v1/tax-classes':
          return ok([]);
        case `GET ${PREFS_PATH}`:
          return ok(emptyPrefs);
        case `PUT ${PREFS_PATH}`:
          return ok({
            table_key: 'catalog.products',
            updated_at: null,
            ...(request.body as object),
          });
        default:
          return undefined;
      }
    },
  });
}

describe('products list', () => {
  it('sends the list state from the URL to the API and renders rows', async () => {
    api = productsApi();
    renderApp('/t/acme/management/catalog/products?q=chai&sort=-standard_price&status=active');

    expect(await screen.findByRole('link', { name: 'Masala Chai 250g' }, FIND_OPTS)).toBeVisible();
    expect(screen.getByText('CHAI-250')).toBeInTheDocument();
    expect(screen.getByText('Tea')).toBeInTheDocument();

    const params = api.callsTo('GET', '/api/v1/products')[0]?.config.params as unknown;
    expect(params).toEqual({
      page: '1',
      page_size: '25',
      sort: '-standard_price',
      status: 'active',
      q: 'chai',
    });
    // The search box shows the URL's search.
    expect(screen.getByRole('textbox', { name: 'Search name, SKU or barcode' })).toHaveValue(
      'chai',
    );
  });

  it('saves the current filters as a named view', async () => {
    api = productsApi();
    const user = userEvent.setup();
    renderApp('/t/acme/management/catalog/products?status=active&sort=-updated_at');
    await screen.findByRole('link', { name: 'Masala Chai 250g' }, FIND_OPTS);

    await user.click(screen.getByRole('button', { name: /Views/ }));
    await user.click(await screen.findByRole('button', { name: /Save current view/ }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Name'), 'Active, newest first');
    await user.click(within(dialog).getByRole('button', { name: 'Save view' }));

    await waitFor(() => {
      expect(api?.callsTo('PUT', PREFS_PATH)).toHaveLength(1);
    });
    const body = api.callsTo('PUT', PREFS_PATH)[0]?.body as {
      saved_views: { name: string; query: string }[];
    };
    expect(body.saved_views).toEqual([
      expect.objectContaining({
        name: 'Active, newest first',
        query: 'sort=-updated_at&status=active',
      }),
    ]);
    // The active view's name replaces the "Views" label.
    expect(
      await screen.findByRole('button', { name: /Active, newest first/ }, FIND_OPTS),
    ).toBeInTheDocument();
  });

  it('hides a column and saves the layout', async () => {
    api = productsApi();
    const user = userEvent.setup();
    renderApp('/t/acme/management/catalog/products');
    await screen.findByRole('link', { name: 'Masala Chai 250g' }, FIND_OPTS);
    expect(screen.getByRole('columnheader', { name: /SKU/ })).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Column settings' }));
    const columns = await screen.findByRole('list', { name: 'Columns' });
    // Name identifies the row, so it can't be hidden.
    expect(within(columns).getByRole('checkbox', { name: 'Name' })).toBeDisabled();
    await user.click(within(columns).getByRole('checkbox', { name: 'SKU' }));

    await waitFor(() => {
      expect(screen.queryByRole('columnheader', { name: /SKU/ })).not.toBeInTheDocument();
    });
    const body = api.callsTo('PUT', PREFS_PATH)[0]?.body as {
      columns: { key: string; visible: boolean }[];
    };
    expect(body.columns.find((c) => c.key === 'sku')).toMatchObject({ visible: false });
  });

  it('shows an error with retry when the list fails', async () => {
    let failing = true;
    api = productsApi(() => (failing ? fail(500, 'INTERNAL_ERROR') : page([PRODUCT])));
    const user = userEvent.setup();
    renderApp('/t/acme/management/catalog/products');

    const retry = await screen.findByRole('button', { name: /Try again|Retry/ }, FIND_OPTS);
    failing = false;
    await user.click(retry);
    expect(await screen.findByRole('link', { name: 'Masala Chai 250g' }, FIND_OPTS)).toBeVisible();
  });
});
