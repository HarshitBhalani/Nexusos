import { z } from 'zod';
import { apiClient, apiGet, apiSend, apiUrl, parseEnvelope } from '@/services/api';
import { successEnvelopeSchema } from '@/services/api/envelope';

/** Real-time notifications, preferences & SSE stream (tag `notifications`). */

export const notificationSchema = z.object({
  id: z.string(),
  seq: z.number().int(),
  type: z.string(),
  severity: z.enum(['info', 'success', 'warning', 'error']),
  title: z.string(),
  body: z.string(),
  entity_type: z.string().optional(),
  entity_id: z.string().nullable().optional(),
  link: z.string().optional(),
  read_at: z.string().nullable(),
  archived_at: z.string().nullable(),
  created_at: z.string(),
});
export type NotificationItem = z.infer<typeof notificationSchema>;

export const notificationCursorMetaSchema = z.object({
  next_cursor: z.string().nullable(),
  has_more: z.boolean(),
  unread_count: z.number().int(),
});
export type NotificationCursorMeta = z.infer<typeof notificationCursorMetaSchema>;

export interface NotificationPage {
  items: NotificationItem[];
  meta: NotificationCursorMeta;
}

export const notificationPreferenceSchema = z.object({
  event_type: z.string(),
  label: z.string(),
  description: z.string(),
  in_app: z.boolean(),
  push: z.boolean(),
  email: z.boolean(),
});
export type NotificationPreference = z.infer<typeof notificationPreferenceSchema>;

export const streamEventSchema = z.object({
  id: z.string(),
  seq: z.number().int(),
  type: z.string(),
  severity: z.enum(['info', 'success', 'warning', 'error']),
  title: z.string(),
  body: z.string(),
  entity_type: z.string().optional(),
  entity_id: z.string().nullable().optional(),
  link: z.string().optional(),
  created_at: z.string(),
});
export type StreamEvent = z.infer<typeof streamEventSchema>;

export const SEVERITY_TONE = {
  info: 'info',
  success: 'success',
  warning: 'warning',
  error: 'danger',
} as const;

const enc = (value: string) => encodeURIComponent(value);

export const notificationsApi = {
  list: async (params: Record<string, string>): Promise<NotificationPage> => {
    const response = await apiClient.get<unknown>('/api/v1/notifications', { params });
    const items = parseEnvelope(response, z.array(notificationSchema));
    const envelope = successEnvelopeSchema.parse(response.data);
    const meta = notificationCursorMetaSchema.parse(envelope.meta);
    return { items, meta };
  },
  unreadCount: () =>
    apiGet('/api/v1/notifications/unread-count', z.object({ count: z.number().int() })),
  markRead: (id: string) =>
    apiSend('POST', `/api/v1/notifications/${enc(id)}/read`, undefined, notificationSchema),
  archive: (id: string) =>
    apiSend('POST', `/api/v1/notifications/${enc(id)}/archive`, undefined, notificationSchema),
  markAllRead: () =>
    apiSend(
      'POST',
      '/api/v1/notifications/read-all',
      undefined,
      z.object({ updated: z.number().int() }),
    ),
  preferences: () =>
    apiGet('/api/v1/notifications/preferences', z.array(notificationPreferenceSchema)),
  updatePreferences: (
    preferences: Array<{ event_type: string; in_app: boolean; push: boolean; email: boolean }>,
  ) =>
    apiSend(
      'PUT',
      '/api/v1/notifications/preferences',
      { preferences },
      z.array(notificationPreferenceSchema),
    ),
};

export const notificationsKeys = {
  all: ['notifications'] as const,
  list: (params: Record<string, string>) => ['notifications', 'list', params] as const,
  unreadCount: ['notifications', 'unread-count'] as const,
  preferences: ['notifications', 'preferences'] as const,
};

/** Parses SSE frames from a ReadableStream chunk buffer, invoking onEvent per `notification` frame. */
export function parseSSEBuffer(
  buffer: string,
  onEvent: (id: string, ev: StreamEvent) => void,
): string {
  const blocks = buffer.split(/\r?\n\r?\n/);
  const remainder = blocks.pop() ?? '';
  for (const block of blocks) {
    let curId = '';
    let curEvent = '';
    const dataLines: string[] = [];
    for (const rawLine of block.split(/\r?\n/)) {
      if (rawLine === '' || rawLine.startsWith(':') || rawLine.startsWith('retry:')) {
        continue;
      }
      if (rawLine.startsWith('id:')) {
        curId = rawLine.slice(3).trim();
      } else if (rawLine.startsWith('event:')) {
        curEvent = rawLine.slice(6).trim();
      } else if (rawLine.startsWith('data:')) {
        dataLines.push(rawLine.slice(5).trimStart());
      }
    }
    if (curEvent === 'notification' && dataLines.length > 0) {
      try {
        const parsed = streamEventSchema.safeParse(JSON.parse(dataLines.join('\n')));
        if (parsed.success) {
          onEvent(curId !== '' ? curId : String(parsed.data.seq), parsed.data);
        }
      } catch {
        // Ignore malformed frame.
      }
    }
  }
  return remainder;
}

export async function consumeNotificationStream({
  token,
  lastEventId,
  signal,
  onEvent,
}: {
  token: string;
  lastEventId?: string;
  signal: AbortSignal;
  onEvent: (id: string, ev: StreamEvent) => void;
}): Promise<void> {
  const headers: Record<string, string> = {
    Accept: 'text/event-stream',
    Authorization: `Bearer ${token}`,
  };
  if (lastEventId !== undefined && lastEventId !== '') {
    headers['Last-Event-ID'] = lastEventId;
  }
  const response = await fetch(apiUrl('/api/v1/events/stream'), {
    method: 'GET',
    headers,
    credentials: 'include',
    signal,
  });
  if (!response.ok || response.body === null) {
    throw new Error(`SSE status ${String(response.status)}`);
  }
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buf = '';
  for (;;) {
    const { value, done } = await reader.read();
    if (done) {
      break;
    }
    buf += decoder.decode(value, { stream: true });
    buf = parseSSEBuffer(buf, onEvent);
  }
}
