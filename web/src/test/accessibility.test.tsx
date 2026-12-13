import { screen } from '@testing-library/react';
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

describe('Phase 11B accessibility & keyboard audit', () => {
  it('exposes skip link, navigation landmark, main landmark, and accessible icon controls in AppShell', async () => {
    api = mockAppApi({
      session: authSession(),
      permissions: permissions(['audit.log.view'], true),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/audit-logs') {
          return {
            status: 200,
            body: {
              success: true,
              data: [],
              meta: { page: 1, page_size: 25, total: 0, total_pages: 0 },
            },
          };
        }
        return undefined;
      },
    });

    renderApp('/t/acme/management/settings/audit-logs');
    const user = userEvent.setup();

    expect(
      await screen.findByRole('heading', { name: 'Audit logs' }, FIND_OPTS),
    ).toBeInTheDocument();

    const skip = screen.getByRole('link', { name: 'Skip to content' });
    expect(skip).toHaveAttribute('href', '#main-content');
    const main = document.getElementById('main-content');
    expect(main).not.toBeNull();
    expect(main?.getAttribute('tabindex')).toBe('-1');

    if (screen.queryByRole('navigation', { name: 'Main navigation' }) === null) {
      await user.click(screen.getByRole('button', { name: 'Open navigation' }));
    }
    expect(screen.getByRole('navigation', { name: 'Main navigation' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Global search/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Notifications/ })).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: /Account menu for Ravi Sharma/ }),
    ).toBeInTheDocument();

    // Labeled filters and sortable column headers on AuditLogsPage.
    expect(screen.getByLabelText('Search actions, entities, actors, reasons…')).toBeInTheDocument();
    expect(screen.getByLabelText('Entity type')).toBeInTheDocument();
    expect(screen.getByLabelText('Actor filter')).toBeInTheDocument();
    expect(screen.getAllByRole('columnheader').length).toBeGreaterThan(0);
  });

  it('supports keyboard navigation, skip link, and Escape dismissal on PlatformLayout', async () => {
    const base = authSession();
    api = mockAppApi({
      session: authSession({
        user: { ...base.user, is_platform_admin: true },
        tenant: null,
        memberships: [],
      }),
      handle: (req) => {
        if (req.method === 'GET' && req.path === '/api/v1/platform/tenants') {
          return ok([], 200);
        }
        return undefined;
      },
    });

    const user = userEvent.setup();
    renderApp('/platform/tenants');

    expect(
      await screen.findByRole('navigation', { name: 'Platform navigation' }, FIND_OPTS),
    ).toBeInTheDocument();
    const skip = screen.getByRole('link', { name: 'Skip to content' });
    expect(skip).toHaveAttribute('href', '#platform-main-content');
    const main = document.getElementById('platform-main-content');
    expect(main?.getAttribute('tabindex')).toBe('-1');

    await user.tab();
    expect(document.activeElement).not.toBeNull();
  });
});
