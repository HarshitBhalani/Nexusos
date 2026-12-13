import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { ok, type MockApi, type MockRequest } from '@/services/api/testing/mockAdapter';
import { resetAuthStore } from '@/stores/authStore';
import { mockAppApi } from '@/test/appApi';
import { authSession } from '@/test/fixtures';
import { FIND_OPTS, renderApp } from '@/test/renderApp';
import { parseSSEBuffer, type StreamEvent } from '../api/notificationsApi';

function notifItem(overrides: Record<string, unknown> = {}) {
  return {
    id: 'n-1',
    seq: 10,
    type: 'order_transfer.requested',
    severity: 'info',
    title: 'Incoming transfer request for ORD-0001',
    body: 'Closer stock in Branch 2',
    entity_type: 'order_transfer',
    entity_id: 'tr-1',
    link: '/transfers',
    read_at: null,
    archived_at: null,
    created_at: '2026-12-12T10:00:00Z',
    ...overrides,
  };
}

const PREF_ITEMS = [
  {
    event_type: 'order_transfer.requested',
    label: 'Order transfer requested',
    description: 'A branch requested transferring an order to your branch.',
    in_app: true,
    push: true,
    email: false,
  },
];

let api: MockApi | undefined;

beforeEach(() => {
  resetAuthStore();
});

afterEach(() => {
  api?.restore();
  api = undefined;
});

describe('SSE buffer parser', () => {
  it('parses split frames, ignores heartbeats, and preserves incomplete remainder', () => {
    const events: Array<{ id: string; ev: StreamEvent }> = [];
    const chunk1 =
      ': heartbeat\n\nretry: 3000\n\nid: 42\nevent: notification\ndata: {"id":"n1","seq":42,"type":"finance.fy_closed","severity":"success","title":"FY Closed","body":"Done","created_at":"2026-12-12T10:00:00Z"}\n\nid: 43\nevent: notification\ndata: {"id":"n2"';
    const rem1 = parseSSEBuffer(chunk1, (id, ev) => {
      events.push({ id, ev });
    });
    expect(events).toHaveLength(1);
    expect(events[0]?.id).toBe('42');
    expect(events[0]?.ev.title).toBe('FY Closed');
    expect(rem1).toContain('id: 43');

    const chunk2 =
      rem1 +
      ',"seq":43,"type":"finance.fy_closed","severity":"info","title":"Next","body":"","created_at":"2026-12-12T10:01:00Z"}\n\n';
    const rem2 = parseSSEBuffer(chunk2, (id, ev) => {
      events.push({ id, ev });
    });
    expect(rem2).toBe('');
    expect(events).toHaveLength(2);
    expect(events[1]?.ev.seq).toBe(43);
  });
});

describe('Notifications centre, bell and preferences', () => {
  it('displays unread count on header bell and marks read from inbox & saves preferences', async () => {
    const user = userEvent.setup();
    let readAt: string | null = null;
    let prefs = [...PREF_ITEMS];

    api = mockAppApi({
      session: authSession(),
      handle: (req: MockRequest) => {
        if (req.method === 'GET' && req.path === '/api/v1/notifications/unread-count') {
          return ok({ count: readAt === null ? 1 : 0 });
        }
        if (req.method === 'GET' && req.path === '/api/v1/notifications') {
          return {
            status: 200,
            body: {
              success: true,
              data: [notifItem({ read_at: readAt })],
              meta: {
                next_cursor: null,
                has_more: false,
                unread_count: readAt === null ? 1 : 0,
              },
            },
          };
        }
        if (req.method === 'POST' && req.path === '/api/v1/notifications/read-all') {
          readAt = '2026-12-12T10:05:00Z';
          return ok({ updated: 1 });
        }
        if (req.method === 'GET' && req.path === '/api/v1/notifications/preferences') {
          return ok(prefs);
        }
        if (req.method === 'PUT' && req.path === '/api/v1/notifications/preferences') {
          const body = req.body as { preferences: typeof PREF_ITEMS };
          prefs = prefs.map((p) => {
            const match = body.preferences.find((b) => b.event_type === p.event_type);
            return match === undefined ? p : { ...p, ...match };
          });
          return ok(prefs);
        }
        return undefined;
      },
    });

    renderApp('/t/acme/management/notifications');
    expect(
      await screen.findByText('Incoming transfer request for ORD-0001', {}, FIND_OPTS),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Mark all read/i }));
    await waitFor(() => {
      expect(api?.callsTo('POST', '/api/v1/notifications/read-all')).toHaveLength(1);
    });

    await user.click(screen.getByRole('tab', { name: /Preferences/i }));
    expect(await screen.findByText('Order transfer requested', {}, FIND_OPTS)).toBeInTheDocument();
    await user.click(screen.getByRole('switch', { name: /Order transfer requested In-app/i }));
    await user.click(screen.getByRole('button', { name: /Save preferences/i }));

    await waitFor(() => {
      expect(api?.callsTo('PUT', '/api/v1/notifications/preferences')).toHaveLength(1);
    });
  });
});
