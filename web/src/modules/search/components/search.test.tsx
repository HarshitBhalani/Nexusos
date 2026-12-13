import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { ok, type MockApi, type MockRequest } from '@/services/api/testing/mockAdapter';
import { resetAuthStore } from '@/stores/authStore';
import { mockAppApi } from '@/test/appApi';
import { authSession } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

describe('Global search (Ctrl/Cmd+K) and recent searches', () => {
  it('opens with Ctrl+K, removes recent item, searches, saves recent and navigates', async () => {
    const user = userEvent.setup();
    let recentItems = [
      {
        id: 'rec-1',
        query: 'Old query',
        types: [],
        entity_type: '',
        entity_id: null,
        label: 'Old query',
        link: '',
        created_at: '2026-12-12T09:00:00Z',
      },
    ];

    api = mockAppApi({
      session: authSession(),
      handle: (req: MockRequest) => {
        if (req.method === 'GET' && req.path === '/api/v1/search/recent') {
          return ok(recentItems);
        }
        if (req.method === 'DELETE' && req.path === '/api/v1/search/recent/rec-1') {
          recentItems = [];
          return { status: 204, body: undefined };
        }
        if (req.method === 'GET' && req.path === '/api/v1/search') {
          return ok({
            query: 'Horizon',
            types: ['customers', 'orders'],
            hits: [
              {
                type: 'customers',
                id: 'c-1',
                title: 'Horizon Traders',
                subtitle: 'CUST-01 · 9876543210',
                status: 'active',
                link: '/customers/c-1',
              },
            ],
          });
        }
        if (req.method === 'POST' && req.path === '/api/v1/search/recent') {
          return ok(
            {
              id: 'rec-2',
              query: 'Horizon',
              types: [],
              entity_type: 'customers',
              entity_id: 'c-1',
              label: 'Horizon Traders',
              link: '/customers/c-1',
              created_at: '2026-12-12T10:00:00Z',
            },
            201,
          );
        }
        return undefined;
      },
    });

    const router = renderApp('/t/acme/management/dashboard');
    expect(
      await screen.findByRole('heading', { name: 'Management workspace' }, FIND_OPTS),
    ).toBeInTheDocument();

    // Open search modal via Ctrl+K keyboard shortcut.
    await user.keyboard('{Control>}k{/Control}');
    expect(await screen.findByText('Old query', {}, FIND_OPTS)).toBeInTheDocument();

    // Remove recent item.
    await user.click(screen.getByRole('button', { name: /Remove Old query/i }));
    await waitFor(() => {
      expect(api?.callsTo('DELETE', '/api/v1/search/recent/rec-1')).toHaveLength(1);
    });

    // Type search query & select matching hit.
    await user.type(screen.getByLabelText('Global search query'), 'Horizon');
    expect(await screen.findByText('Horizon Traders', {}, FIND_OPTS)).toBeInTheDocument();

    await user.click(screen.getByText('Horizon Traders'));
    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/search/recent')).toHaveLength(1);
      expect(router.state.location.pathname).toBe('/t/acme/management/customers/c-1');
    });
  });
});
