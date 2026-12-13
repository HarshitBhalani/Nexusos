import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import {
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
import { useTourStore } from './model/tourStore';

const DASHBOARD = '/t/acme/management/dashboard';

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
  useTourStore.getState().stop();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

function savedTour(request: MockRequest): MockReply {
  const key = request.path.split('/').pop() ?? '';
  const body = request.body as { status: string };
  return ok({ key, status: body.status, updated_at: '2026-12-05T10:00:00Z' });
}

function toursMock(
  tours: { key: string; status: string }[],
  perms: MyPermissions = permissions([], true),
  extra: (request: MockRequest) => MockReply | undefined = () => undefined,
) {
  api = mockAppApi({
    session: authSession(),
    permissions: perms,
    handle: (request) => {
      const custom = extra(request);
      if (custom !== undefined) {
        return custom;
      }
      if (request.method === 'GET' && request.path === '/api/v1/me/tours') {
        return ok(tours.map((tour) => ({ ...tour, updated_at: '2026-12-01T10:00:00Z' })));
      }
      if (request.method === 'PUT' && request.path.startsWith('/api/v1/me/tours/')) {
        return savedTour(request);
      }
      return undefined;
    },
  });
  return api;
}

describe('welcome and guided tour', () => {
  it('walks a new owner through the tour and records it as completed', async () => {
    toursMock([]);
    const user = userEvent.setup();
    renderApp(DASHBOARD);

    expect(await screen.findByText('Welcome, Ravi', {}, FIND_OPTS)).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Show me around' }));

    expect(await screen.findByText('Welcome to NexusOS')).toBeVisible();
    // Anchors that aren't on screen (one business, so no business switcher) are skipped.
    for (const title of ['Workspaces', 'Products and customers', 'Your team', 'Your account']) {
      await user.click(screen.getByRole('button', { name: 'Next' }));
      expect(await screen.findByText(title)).toBeVisible();
    }
    expect(screen.queryByText('Your businesses')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Finish' }));

    await waitFor(() => {
      expect(api?.callsTo('PUT', '/api/v1/me/tours/management_basics')[0]?.body).toEqual({
        status: 'completed',
      });
    });
    await waitFor(() => {
      expect(screen.queryByText('Welcome, Ravi')).toBeNull();
    });
  });

  it('leaves out steps the role can’t use, and closing early dismisses', async () => {
    toursMock([], permissions(['org.branch.view'], false));
    const user = userEvent.setup();
    renderApp(DASHBOARD);

    await user.click(await screen.findByRole('button', { name: 'Show me around' }, FIND_OPTS));
    await user.click(await screen.findByRole('button', { name: 'Next' }));
    await user.click(await screen.findByRole('button', { name: 'Next' }));
    // Straight from Workspaces to the account step: no products or team steps for this role.
    expect(await screen.findByText('Your account')).toBeVisible();
    expect(screen.queryByText('Your team')).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Previous' }));
    await user.click(screen.getByRole('button', { name: 'Close' }));
    await waitFor(() => {
      expect(api?.callsTo('PUT', '/api/v1/me/tours/management_basics')[0]?.body).toEqual({
        status: 'dismissed',
      });
    });
  });

  it('remembers “Not now” and replays the tour from the account menu', async () => {
    toursMock([]);
    const user = userEvent.setup();
    renderApp(DASHBOARD);

    await user.click(await screen.findByRole('button', { name: 'Not now' }, FIND_OPTS));
    await waitFor(() => {
      expect(screen.queryByText('Welcome, Ravi')).toBeNull();
    });
    expect(api?.callsTo('PUT', '/api/v1/me/tours/management_basics')[0]?.body).toEqual({
      status: 'dismissed',
    });

    await user.click(screen.getByRole('button', { name: 'Account menu for Ravi Sharma' }));
    await user.click(await screen.findByRole('menuitem', { name: /Take a tour/ }));
    expect(await screen.findByText('Welcome to NexusOS')).toBeVisible();
  });

  it('is not offered again once seen', async () => {
    toursMock([{ key: 'management_basics', status: 'completed' }]);
    renderApp(DASHBOARD);
    expect(
      await screen.findByRole('heading', { name: 'Management workspace' }, FIND_OPTS),
    ).toBeVisible();
    await waitFor(() => {
      expect(api?.callsTo('GET', '/api/v1/me/tours')).toHaveLength(1);
    });
    expect(screen.queryByRole('button', { name: 'Show me around' })).toBeNull();
  });
});

const CHECKLIST = {
  dismissed: false,
  items: [
    { key: 'products', title: 'Add your products', done: true, path: 'catalog/products' },
    { key: 'customers', title: 'Add your customers', done: false, path: 'customers' },
    { key: 'team', title: 'Invite your team', done: false, path: 'settings/team' },
    {
      key: 'price_lists',
      title: 'Set up price lists or offers',
      done: true,
      path: 'pricing/price-lists',
    },
  ],
};

describe('setup checklist', () => {
  it('shows what is left with links, and can be hidden', async () => {
    let dismissed = false;
    toursMock(
      [{ key: 'management_basics', status: 'completed' }],
      permissions([], true),
      (request) => {
        switch (`${request.method} ${request.path}`) {
          case 'GET /api/v1/onboarding/checklist':
            return ok({ ...CHECKLIST, dismissed });
          case 'POST /api/v1/onboarding/checklist/dismiss':
            dismissed = true;
            return noContent();
          default:
            return undefined;
        }
      },
    );
    const user = userEvent.setup();
    renderApp(DASHBOARD);

    const card = (await screen.findByText('Finish setting up', {}, FIND_OPTS)).closest('.ant-card');
    if (!(card instanceof HTMLElement)) {
      throw new Error('no card');
    }
    expect(within(card).getByText('2 of 4 done')).toBeVisible();
    expect(within(card).getByRole('link', { name: /Invite your team/ })).toHaveAttribute(
      'href',
      '/t/acme/management/settings/team',
    );
    expect(within(card).queryByRole('link', { name: /Add your products/ })).toBeNull();

    await user.click(within(card).getByRole('button', { name: 'Hide checklist' }));
    await waitFor(() => {
      expect(screen.queryByText('Finish setting up')).toBeNull();
    });
  });

  it('is not shown to people who don’t manage the business', async () => {
    toursMock([{ key: 'management_basics', status: 'completed' }], permissions([], false));
    renderApp(DASHBOARD);
    expect(
      await screen.findByRole('heading', { name: 'Management workspace' }, FIND_OPTS),
    ).toBeVisible();
    expect(api?.callsTo('GET', '/api/v1/onboarding/checklist')).toHaveLength(0);
  });

  it('launches role-specific tours filtered by permissions from the account menu', async () => {
    toursMock(
      [{ key: 'management_basics', status: 'completed' }],
      permissions(['pos.sale.create', 'pos.session.manage'], false),
    );
    const user = userEvent.setup();
    renderApp(DASHBOARD);

    await user.click(await screen.findByRole('button', { name: /Account menu for/ }, FIND_OPTS));
    await user.hover(await screen.findByText('Role guides'));
    await user.click(await screen.findByText('Cashier & POS guide'));

    expect(await screen.findByText('Retail POS till')).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(await screen.findByText('Counter billing')).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Next' }));
    await user.click(screen.getByRole('button', { name: 'Finish' }));

    await waitFor(() => {
      expect(api?.callsTo('PUT', '/api/v1/me/tours/cashier_retail')[0]?.body).toEqual({
        status: 'completed',
      });
    });
  });
});
