import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '@/services/api';
import { errorKindFromApiError, errorKindFromParam } from './errorCatalog';
import { ErrorState } from './ErrorState';

describe('ErrorState', () => {
  it('shows title, status and the request ID', () => {
    render(
      <MemoryRouter>
        <ErrorState kind="unavailable" requestId="req-123" />
      </MemoryRouter>,
    );

    expect(screen.getByText('Service temporarily unavailable')).toBeInTheDocument();
    expect(screen.getByText('Error 503')).toBeInTheDocument();
    expect(screen.getByText('req-123')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Go to dashboard' })).toBeInTheDocument();
  });

  it('offers retry only for retryable errors', async () => {
    const onRetry = vi.fn();
    const { rerender } = render(
      <MemoryRouter>
        <ErrorState kind="server" onRetry={onRetry} />
      </MemoryRouter>,
    );

    await userEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(onRetry).toHaveBeenCalledOnce();

    rerender(
      <MemoryRouter>
        <ErrorState kind="forbidden" onRetry={onRetry} />
      </MemoryRouter>,
    );
    expect(screen.queryByRole('button', { name: 'Try again' })).not.toBeInTheDocument();
  });
});

describe('error kind mapping', () => {
  it('prefers "offline" over "network" when the browser is offline', () => {
    const error = new ApiError({ kind: 'network', status: 0, code: 'NETWORK_ERROR', message: '' });
    expect(errorKindFromApiError(error, false)).toBe('offline');
    expect(errorKindFromApiError(error, true)).toBe('network');
  });

  it('maps URL segments by status code or kind name', () => {
    expect(errorKindFromParam('429')).toBe('rate-limited');
    expect(errorKindFromParam('network')).toBe('network');
    expect(errorKindFromParam('999')).toBeUndefined();
  });
});
