import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { fail, ok, type MockApi, type MockReply } from '@/services/api/testing/mockAdapter';
import { resetAuthStore } from '@/stores/authStore';
import { mockAppApi } from '@/test/appApi';
import { authSession, permissions } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';

const CUSTOMER = {
  id: 'c-1',
  code: 'C-0001',
  name: 'Sharma Stores',
  legal_name: '',
  type: 'business',
  group: null,
  is_group_billing_account: false,
  price_group: null,
  phone: null,
  email: null,
  gst_registration: 'unregistered',
  gstin: null,
  state_code: null,
  credit_limit: null,
  credit_days: null,
  opening_balance: '0.00',
  approval_status: 'pending',
  approval_note: '',
  reviewed_by: null,
  reviewed_at: null,
  status: 'active',
  notes: '',
  archived_at: null,
  created_by: 'user-1',
  created_at: '2026-12-05T10:00:00Z',
  updated_at: '2026-12-05T10:00:00Z',
  version: 1,
  contacts: [],
  addresses: [],
};

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

function customersApi(create: () => MockReply): MockApi {
  return mockAppApi({
    session: authSession(),
    // A clerk: can create customers but not approve them or see price groups.
    permissions: permissions(['customers.customer.view', 'customers.customer.create']),
    handle: (request) => {
      switch (`${request.method} ${request.path}`) {
        case 'POST /api/v1/customers':
          return create();
        case 'GET /api/v1/customers/c-1':
          return ok(CUSTOMER);
        case 'GET /api/v1/customer-groups':
          return ok([]);
        default:
          return undefined;
      }
    },
  });
}

describe('new customer', () => {
  it('shows server field errors, including on the contact, then creates', async () => {
    let attempt = 0;
    api = customersApi(() => {
      attempt += 1;
      return attempt === 1
        ? fail(422, 'VALIDATION_FAILED', {
            fields: { phone: 'Enter a valid phone number.', 'contacts[0].email': 'Bad email.' },
          })
        : ok(CUSTOMER, 201);
    });
    const user = userEvent.setup();
    const router = renderApp('/t/acme/management/customers/new');

    expect(
      await screen.findByText(/start as pending until someone who approves/, {}, FIND_OPTS),
    ).toBeInTheDocument();
    const [customerName, contactName] = screen.getAllByLabelText(/^Name/);
    if (customerName === undefined || contactName === undefined) {
      throw new Error('name fields missing');
    }
    await user.type(customerName, '  Sharma Stores ');
    await user.click(screen.getByLabelText(/^Type/));
    await user.click(await screen.findByTitle('Business'));
    await user.type(screen.getAllByLabelText(/^Phone/)[0] as HTMLElement, '98200 12345');
    await user.type(contactName, 'Anil Sharma');
    await user.click(screen.getByRole('button', { name: /Create customer/ }));

    expect(
      await screen.findByText('Enter a valid phone number.', {}, FIND_OPTS),
    ).toBeInTheDocument();
    expect(screen.getByText('Bad email.')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Create customer/ }));
    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/t/acme/management/customers/c-1');
    });

    const body = api.callsTo('POST', '/api/v1/customers')[1]?.body as Record<string, unknown>;
    expect(body).toMatchObject({
      name: 'Sharma Stores',
      type: 'business',
      phone: '98200 12345',
      gst_registration: 'unregistered',
      gstin: null,
      opening_balance: '0',
      contacts: [{ name: 'Anil Sharma', phone: null, email: null }],
    });
    // No address line, so no address is sent; code is left to the server.
    expect(body).not.toHaveProperty('addresses', expect.anything());
    expect(body.code).toBeUndefined();
  });

  it('checks the GSTIN checksum before sending', async () => {
    api = customersApi(() => ok(CUSTOMER, 201));
    const user = userEvent.setup();
    renderApp('/t/acme/management/customers/new');

    const registration = await screen.findByLabelText(/^Registration/, {}, FIND_OPTS);
    await user.click(registration);
    await user.click(await screen.findByTitle('Registered (regular)'));
    await user.type(screen.getAllByLabelText(/^Name/)[0] as HTMLElement, 'Gupta Traders');
    // A valid-looking GSTIN with a wrong check character.
    await user.type(screen.getByLabelText(/^GSTIN/), '27AAPFU0939F1ZW');
    await user.click(screen.getByRole('button', { name: /Create customer/ }));

    const field = screen.getByLabelText(/^GSTIN/).closest('.ant-form-item');
    expect(
      await within(field as HTMLElement).findByText('Check the GSTIN: it is not valid.'),
    ).toBeInTheDocument();
    expect(api.callsTo('POST', '/api/v1/customers')).toHaveLength(0);
  });
});
