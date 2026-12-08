import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import {
  fail,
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

const ROLES = [
  {
    id: 'r-owner',
    key: 'owner',
    name: 'Owner',
    description: '',
    is_system: true,
    is_owner: true,
    permissions: [],
    version: 1,
  },
  {
    id: 'r-cashier',
    key: 'cashier',
    name: 'Cashier',
    description: 'Counter sales',
    is_system: true,
    is_owner: false,
    permissions: ['org.branch.view', 'products.product.view'],
    version: 1,
  },
  {
    id: 'r-manager',
    key: 'manager',
    name: 'Manager',
    description: '',
    is_system: true,
    is_owner: false,
    permissions: ['team.member.view', 'team.member.manage', 'pricing.price.manage'],
    version: 1,
  },
];

const BRANCHES = [
  {
    id: 'b-1',
    business_entity_id: 'e-1',
    name: 'Andheri',
    code: 'AND',
    address: {},
    state_code: '27',
    timezone: 'Asia/Kolkata',
    phone: null,
    status: 'active',
    is_default: true,
    version: 1,
  },
];

function member(overrides: Record<string, unknown>) {
  return {
    membership_id: 'm-1',
    user: { id: 'u-1', name: 'Ravi Sharma', email: 'ravi@example.com' },
    status: 'active',
    is_owner: false,
    is_account_owner: false,
    is_you: false,
    roles: [],
    all_branches: true,
    branch_ids: [],
    joined_at: '2026-12-01T10:00:00Z',
    last_active_at: null,
    version: 1,
    ...overrides,
  };
}

const OWNER = member({
  membership_id: 'm-owner',
  is_owner: true,
  is_account_owner: true,
  is_you: true,
  roles: [{ id: 'r-owner', key: 'owner', name: 'Owner' }],
});
const STAFF = member({
  membership_id: 'm-staff',
  user: { id: 'u-2', name: 'Sita Rao', email: 'sita@example.com' },
  roles: [{ id: 'r-cashier', key: 'cashier', name: 'Cashier' }],
  all_branches: false,
  branch_ids: ['b-1'],
  version: 4,
});

const INVITATION = {
  id: 'inv-1',
  email: 'new@example.com',
  status: 'pending',
  roles: [{ id: 'r-cashier', key: 'cashier', name: 'Cashier' }],
  all_branches: true,
  branch_ids: [],
  expires_at: '2026-12-12T10:00:00Z',
  invited_by: { id: 'u-1', name: 'Ravi Sharma' },
  send_count: 1,
  last_sent_at: '2026-12-05T10:00:00Z',
  accepted_at: null,
  created_at: '2026-12-05T10:00:00Z',
};

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

function teamMock(
  handle: (request: MockRequest) => MockReply | undefined,
  perms: MyPermissions = permissions([], true),
) {
  api = mockAppApi({
    session: authSession(),
    permissions: perms,
    handle: (request) => {
      const custom = handle(request);
      if (custom !== undefined) {
        return custom;
      }
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/team/members':
          return ok([OWNER, STAFF]);
        case 'GET /api/v1/team/invitations':
          return ok([INVITATION]);
        case 'GET /api/v1/roles':
          return ok(ROLES);
        case 'GET /api/v1/branches':
          return ok(BRANCHES);
        default:
          return undefined;
      }
    },
  });
  return api;
}

describe('team members', () => {
  it('lists the team and changes a member’s access', async () => {
    teamMock((request) =>
      request.method === 'PATCH' && request.path === '/api/v1/team/members/m-staff'
        ? ok({ ...STAFF, roles: [{ id: 'r-manager', key: 'manager', name: 'Manager' }] })
        : undefined,
    );
    const user = userEvent.setup();
    renderApp('/t/acme/management/settings/team');

    const row = (await screen.findByText('Sita Rao', {}, FIND_OPTS)).closest('tr');
    if (row === null) {
      throw new Error('no row');
    }
    expect(within(row).getByText('Andheri')).toBeInTheDocument();
    // You and the account owner have no actions.
    expect(screen.queryByRole('button', { name: 'Edit access for Ravi Sharma' })).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Edit access for Sita Rao' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('switch', { name: /^All branches/ }));
    const roles = within(dialog).getByRole('combobox', { name: /Roles/ });
    await user.click(roles);
    await user.click(await screen.findByTitle('Manager'));
    await user.click(within(dialog).getByRole('button', { name: 'Save access' }));

    await waitFor(() => {
      expect(api?.callsTo('PATCH', '/api/v1/team/members/m-staff')[0]?.body).toEqual({
        role_ids: ['r-cashier', 'r-manager'],
        all_branches: true,
        branch_ids: [],
        version: 4,
      });
    });
  });

  it('explains why a member can’t be suspended', async () => {
    teamMock((request) =>
      request.method === 'POST' && request.path === '/api/v1/team/members/m-staff/suspend'
        ? fail(403, 'MEMBER_OUTRANKS_YOU')
        : undefined,
    );
    const user = userEvent.setup();
    renderApp('/t/acme/management/settings/team');

    await user.click(await screen.findByRole('button', { name: 'Suspend Sita Rao' }, FIND_OPTS));
    await user.click(await screen.findByRole('button', { name: 'Suspend' }));
    expect(
      await screen.findByText(
        "This person has access you don't have, so you can't manage them.",
        {},
        FIND_OPTS,
      ),
    ).toBeInTheDocument();
  });
});

describe('invitations', () => {
  it('invites someone and only offers roles within the inviter’s access', async () => {
    const manager = permissions(
      ['team.member.view', 'team.invitation.manage', 'org.branch.view', 'products.product.view'],
      false,
    );
    teamMock(
      (request) =>
        request.method === 'POST' && request.path === '/api/v1/team/invitations'
          ? fail(409, 'INVITATION_EXISTS')
          : undefined,
      manager,
    );
    const user = userEvent.setup();
    renderApp('/t/acme/management/settings/team');

    await user.click(await screen.findByRole('button', { name: /Invite people/ }, FIND_OPTS));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText(/^Email/), 'new@example.com');
    await user.click(within(dialog).getByRole('combobox', { name: /Roles/ }));
    expect(await screen.findByTitle('Manager (beyond your access)')).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    await user.click(screen.getByTitle('Cashier'));
    await user.click(within(dialog).getByRole('button', { name: 'Send invitation' }));

    expect(
      await within(dialog).findByText(/already has a pending invitation/, {}, FIND_OPTS),
    ).toBeInTheDocument();
    expect(api?.callsTo('POST', '/api/v1/team/invitations')[0]?.body).toEqual({
      email: 'new@example.com',
      role_ids: ['r-cashier'],
      all_branches: true,
      branch_ids: [],
    });
  });

  it('resends and cancels a pending invitation', async () => {
    teamMock((request) => {
      switch (`${request.method} ${request.path}`) {
        case 'POST /api/v1/team/invitations/inv-1/resend':
          return ok({ ...INVITATION, send_count: 2 });
        case 'POST /api/v1/team/invitations/inv-1/revoke':
          return ok({ ...INVITATION, status: 'revoked' });
        default:
          return undefined;
      }
    });
    const user = userEvent.setup();
    renderApp('/t/acme/management/settings/team');

    await user.click(await screen.findByRole('tab', { name: 'Invitations' }, FIND_OPTS));
    await user.click(
      await screen.findByRole(
        'button',
        { name: 'Resend invitation to new@example.com' },
        FIND_OPTS,
      ),
    );
    expect(
      await screen.findByText('A new invitation email is on its way.', {}, FIND_OPTS),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Cancel invitation to new@example.com' }));
    await user.click(await screen.findByRole('button', { name: 'Cancel invitation' }));
    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/team/invitations/inv-1/revoke')).toHaveLength(1);
    });
  });
});

describe('roles', () => {
  it('creates a role and locks permissions the user lacks', async () => {
    const admin = permissions(
      ['team.role.view', 'team.role.manage', 'products.product.view'],
      false,
    );
    teamMock((request) => {
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/permissions/catalogue':
          return ok([
            {
              key: 'products.product.view',
              module: 'products',
              description: 'View products',
              branch_scoped: false,
              sensitive: false,
            },
            {
              key: 'pricing.price.manage',
              module: 'pricing',
              description: 'Manage prices',
              branch_scoped: false,
              sensitive: true,
            },
          ]);
        case 'POST /api/v1/roles':
          return ok(
            {
              ...ROLES[1],
              id: 'r-new',
              key: 'stock_viewer',
              name: 'Stock viewer',
              is_system: false,
            },
            201,
          );
        default:
          return undefined;
      }
    }, admin);
    const user = userEvent.setup();
    renderApp('/t/acme/management/settings/roles');

    await user.click(await screen.findByRole('button', { name: /New role/ }, FIND_OPTS));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByRole('checkbox', { name: /Manage prices/ })).toBeDisabled();
    await user.type(within(dialog).getByLabelText(/^Name/), 'Stock viewer');
    await user.click(within(dialog).getByRole('checkbox', { name: /View products/ }));
    await user.click(within(dialog).getByRole('button', { name: 'Create role' }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/roles')[0]?.body).toEqual({
        name: 'Stock viewer',
        description: '',
        permissions: ['products.product.view'],
      });
    });
  });

  it('explains why a role in use can’t be deleted', async () => {
    teamMock((request) => {
      switch (`${request.method} ${request.path}`) {
        case 'GET /api/v1/roles':
          return ok([
            ...ROLES,
            { ...ROLES[1], id: 'r-lead', key: 'lead', name: 'Lead', is_system: false },
          ]);
        case 'GET /api/v1/permissions/catalogue':
          return ok([]);
        case 'DELETE /api/v1/roles/r-lead':
          return fail(409, 'ROLE_IN_USE', { members: 2, pending_invitations: 0 });
        default:
          return undefined;
      }
    });
    const user = userEvent.setup();
    renderApp('/t/acme/management/settings/roles');

    // Built-in roles can't be deleted at all.
    await screen.findByRole('button', { name: 'Edit Cashier' }, FIND_OPTS);
    expect(screen.queryByRole('button', { name: 'Delete Cashier' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Delete Lead' }));
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    expect(
      await screen.findByText(/Take this role away from everyone/, {}, FIND_OPTS),
    ).toBeInTheDocument();
  });
});
