import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { ok, type MockApi, type MockReply } from '@/services/api/testing/mockAdapter';
import { resetAuthStore } from '@/stores/authStore';
import { mockAppApi } from '@/test/appApi';
import { authSession } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';

const STORED = {
  id: 'f-1',
  kind: 'import',
  filename: 'products.csv',
  content_type: 'text/csv',
  size_bytes: 42,
  status: 'pending',
  width: null,
  height: null,
  created_at: '2026-12-05T10:00:00Z',
  confirmed_at: null,
};

const JOB = {
  id: 'job-1',
  kind: 'products',
  file_id: 'f-1',
  filename: 'products.csv',
  options: {},
  status: 'validated',
  mode: null,
  total_rows: 4,
  error_rows: 1,
  create_rows: 2,
  update_rows: 1,
  committed_rows: 0,
  skipped_rows: 0,
  failed_rows: 0,
  error: null,
  created_at: '2026-12-05T10:00:00Z',
  validated_at: '2026-12-05T10:00:05Z',
  commit_started_at: null,
  completed_at: null,
};

const ERROR_ROW = {
  row_no: 3,
  data: { sku: 'TEA-1', name: 'Tea', standard_price: 'abc' },
  errors: { standard_price: 'Enter an amount like 120 or 120.50.' },
  status: 'error',
  action: null,
  target_id: null,
  message: null,
};

const page = (items: unknown[]): MockReply => ({
  status: 200,
  body: {
    success: true,
    data: items,
    meta: { page: 1, page_size: 50, total: items.length, total_pages: 1 },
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

describe('import flow', () => {
  it('uploads a file, shows the checked rows and commits with the chosen mode', async () => {
    let job: Record<string, unknown> = JOB;
    api = mockAppApi({
      session: authSession(),
      handle: (request) => {
        switch (`${request.method} ${request.path}`) {
          case 'GET /api/v1/imports':
            return page([]);
          case 'GET /api/v1/me/tables/dataio.imports':
            return ok({
              table_key: 'dataio.imports',
              columns: [],
              saved_views: [],
              updated_at: null,
            });
          case 'POST /api/v1/files/upload-url':
            return ok({
              file: STORED,
              method: 'PUT',
              url: '/api/v1/files/content/signed-token',
              headers: { 'Content-Type': 'text/csv' },
              expires_at: '2026-12-05T10:15:00Z',
            });
          case 'PUT /api/v1/files/content/signed-token':
            return { status: 204 };
          case 'POST /api/v1/files/f-1/confirm':
            return ok({ ...STORED, status: 'ready', confirmed_at: '2026-12-05T10:00:01Z' });
          case 'POST /api/v1/imports':
            return ok(job, 201);
          case 'GET /api/v1/imports/job-1':
            return ok(job);
          case 'GET /api/v1/imports/job-1/rows':
            return page([ERROR_ROW]);
          case 'POST /api/v1/imports/job-1/commit':
            job = {
              ...JOB,
              status: 'completed',
              mode: 'update_existing',
              committed_rows: 3,
              completed_at: '2026-12-05T10:01:00Z',
            };
            return ok(job);
          default:
            return undefined;
        }
      },
    });
    const user = userEvent.setup();
    const router = renderApp('/t/acme/management/data/imports');

    await user.click(await screen.findByRole('button', { name: /New import/ }, FIND_OPTS));
    const dialog = await screen.findByRole('dialog');
    const input = dialog.querySelector('input[type="file"]');
    if (!(input instanceof HTMLInputElement)) {
      throw new Error('file input missing');
    }
    await user.upload(input, new File(['sku,name\nTEA-1,Tea\n'], 'products.csv', { type: '' }));
    expect(within(dialog).getByText('products.csv')).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Upload and check' }));

    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/t/acme/management/data/imports/job-1');
    });
    expect(api.callsTo('POST', '/api/v1/files/upload-url')[0]?.body).toMatchObject({
      kind: 'import',
      filename: 'products.csv',
      content_type: 'text/csv',
    });
    expect(api.callsTo('PUT', '/api/v1/files/content/signed-token')).toHaveLength(1);
    expect(api.callsTo('POST', '/api/v1/imports')[0]?.body).toEqual({
      kind: 'products',
      file_id: 'f-1',
    });

    // The checked rows, with the problem on the row.
    expect(
      await screen.findByText(/Enter an amount like 120 or 120.50/, {}, FIND_OPTS),
    ).toBeInTheDocument();
    expect(screen.getByText('1 row with errors will be left out.')).toBeInTheDocument();

    // Default mode only adds new records; switching includes the update.
    expect(screen.getByRole('button', { name: 'Import 2 rows' })).toBeEnabled();
    await user.click(screen.getByRole('radio', { name: /Also update the 1 existing record/ }));
    await user.click(screen.getByRole('button', { name: 'Import 3 rows' }));

    expect(await screen.findByText('Imported 3 rows.', {}, FIND_OPTS)).toBeInTheDocument();
    expect(api.callsTo('POST', '/api/v1/imports/job-1/commit')[0]?.body).toEqual({
      mode: 'update_existing',
    });
  });

  it('rejects an unsupported file before uploading', async () => {
    api = mockAppApi({
      session: authSession(),
      handle: (request) =>
        request.path === '/api/v1/imports'
          ? page([])
          : request.path === '/api/v1/me/tables/dataio.imports'
            ? ok({ table_key: 'dataio.imports', columns: [], saved_views: [], updated_at: null })
            : undefined,
    });
    const user = userEvent.setup({ applyAccept: false });
    renderApp('/t/acme/management/data/imports');

    await user.click(await screen.findByRole('button', { name: /New import/ }, FIND_OPTS));
    const dialog = await screen.findByRole('dialog');
    const input = dialog.querySelector('input[type="file"]') as HTMLInputElement;
    await user.upload(input, new File(['x'], 'old.xls'));

    expect(within(dialog).getByText(/Save older .xls files as .xlsx first/)).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: 'Upload and check' })).toBeDisabled();
    expect(api.callsTo('POST', '/api/v1/files/upload-url')).toHaveLength(0);
  });
});
