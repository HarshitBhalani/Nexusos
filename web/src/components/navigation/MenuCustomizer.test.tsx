import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { ok, type MockApi } from '@/services/api/testing/mockAdapter';
import { resetAuthStore } from '@/stores/authStore';
import { mockAppApi } from '@/test/appApi';
import { authSession, permissions } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

describe('workspace menu customisation', () => {
  it('reorders, hides, and resets sections per workspace via /me/tables/menu.{workspace}', async () => {
    let savedCols: { key: string; visible: boolean; width: number | null }[] = [];
    api = mockAppApi({
      session: authSession(),
      permissions: permissions([], true),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/me/tables/menu.management') {
          return ok({
            table_key: 'menu.management',
            columns: savedCols,
            saved_views: [],
            updated_at: null,
          });
        }
        if (req.method === 'PUT' && req.path === '/api/v1/me/tables/menu.management') {
          const body = req.body as {
            columns: { key: string; visible: boolean; width: number | null }[];
          };
          savedCols = body.columns;
          return ok({
            table_key: 'menu.management',
            columns: savedCols,
            saved_views: [],
            updated_at: '2026-12-13T10:00:00Z',
          });
        }
        return undefined;
      },
    });

    const user = userEvent.setup();
    renderApp('/t/acme/management/dashboard');

    await screen.findByRole('heading', { name: 'Management workspace' }, FIND_OPTS);
    if (screen.queryByRole('button', { name: /Customize menu/ }) === null) {
      await user.click(screen.getByRole('button', { name: /Open navigation/ }));
    }
    await user.click(await screen.findByRole('button', { name: /Customize menu/ }, FIND_OPTS));
    const list = await screen.findByRole('list', { name: 'Menu sections' });
    const dialog = list.closest('[role="dialog"]');
    if (!(dialog instanceof HTMLElement)) {
      throw new Error('Menu customizer dialog not found');
    }
    await user.click(within(dialog).getByRole('button', { name: /Move Customers up/ }));
    await user.click(within(dialog).getByRole('switch', { name: 'Show System' }));
    await user.click(within(dialog).getByRole('button', { name: 'Save order' }));

    await waitFor(() => {
      expect(savedCols.length).toBeGreaterThan(0);
    });
    expect(savedCols.find((c) => c.key === 'system')?.visible).toBe(false);
    expect(savedCols.every((c) => /^[a-z][a-z0-9_]{0,39}$/.test(c.key))).toBe(true);
    const custIdx = savedCols.findIndex((c) => c.key === 'customers_section');
    const catIdx = savedCols.findIndex((c) => c.key === 'catalog');
    expect(custIdx).toBeGreaterThan(-1);
    expect(custIdx).toBeLessThan(catIdx);

    const nav = screen.getByRole('navigation', { name: 'Main navigation' });
    expect(within(nav).queryByText('System')).toBeNull();

    await user.click(screen.getByRole('button', { name: /Customize menu/ }));
    const resetList = await screen.findByRole('list', { name: 'Menu sections' });
    const resetDialog = resetList.closest('[role="dialog"]');
    if (!(resetDialog instanceof HTMLElement)) {
      throw new Error('Menu customizer reset dialog not found');
    }
    await user.click(within(resetDialog).getByRole('button', { name: /Reset to default/ }));

    await waitFor(() => {
      expect(savedCols).toEqual([]);
    });
  });
});
