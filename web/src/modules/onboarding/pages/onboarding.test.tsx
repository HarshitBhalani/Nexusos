import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { fail, ok, type MockApi, type MockRequest } from '@/services/api/testing/mockAdapter';
import type { MyPermissions } from '@/services/auth/schemas';
import { resetAuthStore } from '@/stores/authStore';
import { mockAppApi } from '@/test/appApi';
import { authSession, permissions } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';
import type { OnboardingState, StepStatus } from '../api/onboardingApi';

const KEYS = [
  ['business_profile', true],
  ['entities_tax', true],
  ['branches', true],
  ['modules', true],
  ['products', false],
  ['customers', false],
  ['team', false],
  ['preferences', false],
] as const;

function wizardState(
  statuses: Partial<Record<(typeof KEYS)[number][0], StepStatus>> = {},
  overrides: Partial<OnboardingState> = {},
): OnboardingState {
  const steps = KEYS.map(([key, required]) => ({
    key,
    required,
    status: statuses[key] ?? 'pending',
    problem: null,
    draft: {},
    completed_at: null,
  }));
  const current = steps.find(
    (step) => step.status === 'pending' || step.status === 'action_required',
  );
  return {
    status: 'in_progress',
    tenant_status: 'onboarding',
    current_step: current?.key ?? 'review',
    started_at: '2026-12-05T09:00:00Z',
    completed_at: null,
    steps,
    ...overrides,
  };
}

const TENANT = {
  id: '11111111-1111-4111-8111-111111111111',
  name: 'Acme Traders',
  slug: 'acme',
  status: 'onboarding',
  country: 'IN',
  currency: 'INR',
  timezone: 'Asia/Kolkata',
  state: null,
  city: null,
  created_at: '2026-12-05T09:00:00Z',
  settings: { date_format: 'DD/MM/YYYY', fy_start_month: 4, enabled_modules: [] },
  version: 3,
};

const ONBOARDING_OWNER: MyPermissions = permissions([], true, {
  tenant_status: 'onboarding',
  enabled_modules: [],
});

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

function mock(
  handle: (request: MockRequest) => ReturnType<typeof ok> | undefined,
  perms: MyPermissions = ONBOARDING_OWNER,
) {
  api = mockAppApi({ session: authSession(), permissions: perms, handle });
  return api;
}

describe('onboarding wizard', () => {
  it('sends an owner from the dashboard to the wizard and saves the profile step', async () => {
    let state = wizardState();
    mock((request) => {
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/onboarding':
          return ok(state);
        case 'GET /api/v1/tenant':
          return ok(TENANT);
        case 'PATCH /api/v1/tenant':
          return ok({ ...TENANT, state: 'Maharashtra', city: 'Pune', version: 4 });
        case 'POST /api/v1/onboarding/steps/business_profile/complete':
          state = wizardState({ business_profile: 'completed' });
          return ok(state);
        case 'GET /api/v1/business-entities':
          return ok([]);
        case 'PUT /api/v1/onboarding/steps/business_profile/draft':
          return ok(state.steps[0]);
        default:
          return undefined;
      }
    });
    const user = userEvent.setup();
    const router = renderApp('/t/acme/management/dashboard');

    expect(
      await screen.findByRole('heading', { name: 'Business profile' }, FIND_OPTS),
    ).toBeVisible();
    expect(router.state.location.pathname).toBe('/t/acme/onboarding');

    // Required field is enforced in the browser first.
    await user.click(screen.getByRole('button', { name: 'Save and continue' }));
    expect(
      await screen.findByText('Enter the state where the business is based.', {}, FIND_OPTS),
    ).toBeInTheDocument();

    await user.type(screen.getByRole('combobox', { name: 'State' }), 'Maharashtra');
    await user.type(screen.getByLabelText(/^City/), 'Pune');
    await user.click(screen.getByRole('button', { name: 'Save and continue' }));

    expect(
      await screen.findByRole('heading', { name: 'Legal entity & GST' }, FIND_OPTS),
    ).toBeVisible();
    expect(api?.callsTo('PATCH', '/api/v1/tenant')[0]?.body).toEqual({
      name: 'Acme Traders',
      state: 'Maharashtra',
      city: 'Pune',
      timezone: 'Asia/Kolkata',
      version: 3,
    });
    expect(api?.callsTo('POST', '/api/v1/onboarding/steps/business_profile/complete')).toHaveLength(
      1,
    );
    // Completing the step cancels the pending draft save.
    expect(api?.callsTo('PUT', '/api/v1/onboarding/steps/business_profile/draft')).toHaveLength(0);
  });

  it('autosaves a draft and restores it when the step reopens', async () => {
    const state = wizardState();
    state.steps = state.steps.map((step) =>
      step.key === 'business_profile' ? { ...step, draft: { city: 'Nashik' } } : step,
    );
    mock((request) => {
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/onboarding':
          return ok(state);
        case 'GET /api/v1/tenant':
          return ok(TENANT);
        case 'PUT /api/v1/onboarding/steps/business_profile/draft':
          return ok(state.steps[0] ?? null);
        default:
          return undefined;
      }
    });
    const user = userEvent.setup();
    renderApp('/t/acme/onboarding');

    const city = await screen.findByLabelText(/^City/, {}, FIND_OPTS);
    expect(city).toHaveValue('Nashik');
    await user.type(city, ' Road');

    await waitFor(
      () => {
        expect(api?.callsTo('PUT', '/api/v1/onboarding/steps/business_profile/draft')).toHaveLength(
          1,
        );
      },
      { timeout: 5000 },
    );
    expect(
      api?.callsTo('PUT', '/api/v1/onboarding/steps/business_profile/draft')[0]?.body,
    ).toMatchObject({ data: { city: 'Nashik Road', name: 'Acme Traders' } });
    expect(await screen.findByText('Draft saved')).toBeInTheDocument();
  });

  it('skips an optional step', async () => {
    let state = wizardState({
      business_profile: 'completed',
      entities_tax: 'completed',
      branches: 'completed',
      modules: 'completed',
    });
    mock((request) => {
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/onboarding':
          return ok(state);
        case 'GET /api/v1/onboarding/checklist':
          return ok({ dismissed: false, items: [] });
        case 'POST /api/v1/onboarding/steps/products/skip':
          state = wizardState({
            business_profile: 'completed',
            entities_tax: 'completed',
            branches: 'completed',
            modules: 'completed',
            products: 'skipped',
          });
          return ok(state);
        default:
          return undefined;
      }
    });
    const user = userEvent.setup();
    renderApp('/t/acme/onboarding');

    expect(await screen.findByRole('heading', { name: /Products/ }, FIND_OPTS)).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Skip for now' }));
    expect(await screen.findByRole('heading', { name: /Customers/ }, FIND_OPTS)).toBeVisible();
  });

  it('explains what blocks the launch', async () => {
    const state = wizardState({
      business_profile: 'completed',
      entities_tax: 'completed',
      modules: 'completed',
      branches: 'action_required',
    });
    state.steps = state.steps.map((step) =>
      step.key === 'branches' ? { ...step, problem: 'Add at least one active branch.' } : step,
    );
    mock((request) =>
      request.method === 'GET' && request.path === '/api/v1/onboarding' ? ok(state) : undefined,
    );
    renderApp('/t/acme/onboarding?step=review');

    const launch = await screen.findByRole('button', { name: 'Launch my business' }, FIND_OPTS);
    expect(launch).toBeDisabled();
    expect(screen.getByText('Finish Branches to launch.')).toBeInTheDocument();
    expect(screen.getByText('Add at least one active branch.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Open Branches' })).toHaveTextContent('Fix');
  });

  it('launches and lands on the dashboard', async () => {
    const done = {
      business_profile: 'completed',
      entities_tax: 'completed',
      branches: 'completed',
      modules: 'completed',
    } as const;
    let launched = false;
    mock((request) => {
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/onboarding':
          return ok(wizardState(done));
        case 'POST /api/v1/onboarding/complete':
          launched = true;
          return ok(
            wizardState(done, { status: 'completed', tenant_status: 'active', current_step: null }),
          );
        case 'GET /api/v1/me/permissions':
          return ok(
            permissions([], true, {
              tenant_status: launched ? 'active' : 'onboarding',
              enabled_modules: [],
            }),
          );
        default:
          return undefined;
      }
    });
    const user = userEvent.setup();
    const router = renderApp('/t/acme/onboarding');

    // With every required step done the wizard resumes at the first optional one.
    expect(await screen.findByRole('heading', { name: /Products/ }, FIND_OPTS)).toBeVisible();
    await user.click(screen.getByRole('button', { name: /Review and launch/ }));
    await user.click(await screen.findByRole('button', { name: 'Launch my business' }));

    expect(
      await screen.findByRole('heading', { name: 'Management workspace' }, FIND_OPTS),
    ).toBeVisible();
    expect(router.state.location.pathname).toBe('/t/acme/management/dashboard');
    expect(screen.queryByRole('button', { name: 'Continue setup' })).not.toBeInTheDocument();
  });
});

describe('workspace gating', () => {
  it('tells staff without setup access that the business is being set up', async () => {
    mock(
      () => undefined,
      permissions(['products.product.view'], false, {
        tenant_status: 'onboarding',
      }),
    );
    renderApp('/t/acme/management/dashboard');
    expect(await screen.findByText('Acme Traders is being set up', {}, FIND_OPTS)).toBeVisible();
  });

  it('shows only the workspaces the business turned on', async () => {
    mock(() => undefined, permissions([], true, { enabled_modules: ['bulk'] }));
    const user = userEvent.setup();
    const router = renderApp('/t/acme/retail/dashboard');

    expect(
      await screen.findByRole('heading', { name: 'Management workspace' }, FIND_OPTS),
    ).toBeVisible();
    expect(router.state.location.pathname).toBe('/t/acme/management/dashboard');
    await user.click(screen.getByRole('combobox', { name: 'Workspace' }));
    const listbox = await screen.findByRole('listbox');
    expect(within(listbox).queryByText('Retail')).not.toBeInTheDocument();
    expect(await screen.findByTitle('Bulk')).toBeInTheDocument();
  });

  it('shows a way back to the wizard while setup is unfinished', async () => {
    mock((request) => (request.path === '/api/v1/products' ? fail(500, 'INTERNAL') : undefined));
    renderApp('/t/acme/management/system/status');
    expect(await screen.findByRole('button', { name: 'Continue setup' }, FIND_OPTS)).toBeVisible();
  });
});
