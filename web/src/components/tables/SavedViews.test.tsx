import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { App } from 'antd';
import { describe, expect, it, vi } from 'vitest';
import { SavedViews } from './SavedViews';
import type { ListController } from './useListState';

function mockList(overrides: Partial<ListController> = {}): ListController {
  return {
    state: { page: 1, pageSize: 25, sort: '-occurred_at', q: 'gst', filters: { status: 'active' } },
    apiParams: { page: '1', page_size: '25', sort: '-occurred_at', q: 'gst', status: 'active' },
    query: 'q=gst&status=active',
    update: vi.fn(),
    applyView: vi.fn(),
    reset: vi.fn(),
    ...overrides,
  };
}

describe('SavedViews polish', () => {
  it('saves, renames, and resets active filters to default view', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    const applyView = vi.fn();
    const list = mockList({ applyView });

    const { rerender } = render(
      <App>
        <SavedViews
          list={list}
          preferences={{
            columns: [],
            saved_views: [{ id: 'v-1', name: 'GST checks', query: 'q=gst&status=active' }],
          }}
          onSave={onSave}
          saving={false}
        />
      </App>,
    );

    await user.click(screen.getByRole('button', { name: /GST checks/ }));
    expect(
      await screen.findByRole('button', { name: /Reset to default view/ }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Rename view GST checks/ }));
    const dialog = await screen.findByRole('dialog');
    const input = within(dialog).getByLabelText('Name');
    await user.clear(input);
    await user.type(input, 'GST priority');
    await user.click(within(dialog).getByRole('button', { name: 'Rename' }));

    expect(onSave).toHaveBeenCalledWith({
      columns: [],
      saved_views: [{ id: 'v-1', name: 'GST priority', query: 'q=gst&status=active' }],
    });

    rerender(
      <App>
        <SavedViews
          list={list}
          preferences={{
            columns: [],
            saved_views: [{ id: 'v-1', name: 'GST priority', query: 'q=gst&status=active' }],
          }}
          onSave={onSave}
          saving={false}
        />
      </App>,
    );
    await user.click(screen.getByRole('button', { name: /GST priority/ }));
    await user.click(await screen.findByRole('button', { name: /Reset to default view/ }));
    expect(applyView).toHaveBeenCalledWith('');
  });
});
