import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { ok, type MockApi, type MockRequest } from '@/services/api/testing/mockAdapter';
import { resetAuthStore } from '@/stores/authStore';
import { mockAppApi } from '@/test/appApi';
import { authSession, permissions } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';

function templateRow(overrides: Record<string, unknown> = {}) {
  return {
    id: 'tpl-1',
    doc_type: 'invoice',
    paper: 'a4p',
    name: 'Standard A4 Tax Invoice',
    is_default: true,
    current_version: 1,
    created_by: null,
    created_at: '2026-12-10T10:00:00Z',
    updated_at: '2026-12-10T10:00:00Z',
    version: 1,
    ...overrides,
  };
}

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

describe('Print templates settings UI', () => {
  it('blocks access without printing.template.view', async () => {
    api = mockAppApi({
      session: authSession(),
      permissions: permissions(['billing.invoice.view']),
    });
    renderApp('/t/acme/management/settings/print-templates');

    expect(
      await screen.findByText("You don't have access to this", {}, FIND_OPTS),
    ).toBeInTheDocument();
  });

  it('lists templates, creates a custom template, duplicates and promotes default', async () => {
    const user = userEvent.setup();
    let list = [templateRow()];

    api = mockAppApi({
      session: authSession(),
      handle: (req: MockRequest) => {
        if (req.method === 'GET' && req.path === '/api/v1/print-templates') {
          return ok(list);
        }
        if (req.method === 'POST' && req.path === '/api/v1/print-templates') {
          const created = {
            ...templateRow({
              id: 'tpl-2',
              name: 'Custom Invoice',
              is_default: false,
            }),
            config: {
              header_title: 'TAX INVOICE',
              show_logo: true,
              show_gstin: true,
              show_hsn: true,
              show_tax_breakup: true,
              show_qr: false,
              footer_text: 'Thank you for your business.',
            },
          };
          list = [...list, created];
          return ok(created, 201);
        }
        if (req.method === 'POST' && req.path === '/api/v1/print-templates/tpl-2/set-default') {
          list = list.map((t) => ({ ...t, is_default: t.id === 'tpl-2' }));
          return ok({
            ...list[1],
            config: {
              header_title: 'TAX INVOICE',
              show_logo: true,
              show_gstin: true,
              show_hsn: true,
              show_tax_breakup: true,
              show_qr: false,
              footer_text: 'Thank you for your business.',
            },
          });
        }
        if (req.method === 'GET' && req.path === '/api/v1/print-templates/tpl-1/versions') {
          return ok([
            {
              id: 'v-1',
              template_id: 'tpl-1',
              version: 1,
              config: {
                header_title: 'TAX INVOICE',
                show_logo: true,
                show_gstin: true,
                show_hsn: true,
                show_tax_breakup: true,
                show_qr: false,
                footer_text: 'Thank you for your business.',
              },
              created_by: null,
              created_at: '2026-12-10T10:00:00Z',
            },
          ]);
        }
        return undefined;
      },
    });

    renderApp('/t/acme/management/settings/print-templates');
    expect(await screen.findByText('Standard A4 Tax Invoice', {}, FIND_OPTS)).toBeInTheDocument();

    // Open version history drawer.
    await user.click(screen.getByRole('button', { name: /Versions/i }));
    expect(
      await screen.findByText(/Version history · Standard A4 Tax Invoice/i, {}, FIND_OPTS),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /^Close$/i }));

    // Create custom template.
    await user.click(screen.getByRole('button', { name: /New template/i }));
    await user.type(screen.getByPlaceholderText(/Custom GST A4 Invoice/i), 'Custom Invoice');
    await user.click(screen.getByRole('button', { name: /Create template/i }));

    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/print-templates')).toHaveLength(1);
    });
    expect(await screen.findByText('Custom Invoice', {}, FIND_OPTS)).toBeInTheDocument();

    // Promote Custom Invoice to default.
    await user.click(screen.getByRole('button', { name: /Set default/i }));
    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/print-templates/tpl-2/set-default')).toHaveLength(1);
    });
  });
});
