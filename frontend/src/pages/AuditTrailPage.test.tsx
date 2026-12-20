import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, describe, expect, it, vi } from 'vitest';
import * as client from '../api/client';
import { AuditTrailPage } from './AuditTrailPage';

describe('AuditTrailPage', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('loads audit logs, renders alert links, and supports Alert ID filtering', async () => {
    const listSpy = vi
      .spyOn(client, 'listAuditLogs')
      .mockResolvedValueOnce({
        audit_logs: [
          {
            id: 5,
            entity_type: 'alert',
            entity_id: 12,
            action: 'alert_review',
            actor: 'local-reviewer',
            previous_status: 'pending',
            new_status: 'confirmed',
            note: 'Confirmed invoice duplication.',
            details: '{}',
            created_at: '2026-12-20T10:00:00Z',
          },
        ],
        limit: 20,
        offset: 0,
        total: 1,
      })
      .mockResolvedValueOnce({
        audit_logs: [],
        limit: 20,
        offset: 0,
        total: 0,
      });

    render(
      <MemoryRouter>
        <AuditTrailPage />
      </MemoryRouter>,
    );

    await waitFor(() => {
      expect(screen.getByText('Confirmed invoice duplication.')).toBeInTheDocument();
    });

    const alertLink = screen.getByRole('link', { name: /Alert #12/i });
    expect(alertLink).toHaveAttribute('href', '/alerts?alertId=12');
    expect(screen.getAllByText('local-reviewer').length).toBeGreaterThanOrEqual(2);

    const filterInput = screen.getByLabelText(/Filter by Alert ID/i);
    await userEvent.type(filterInput, 'abc');
    await userEvent.click(screen.getByRole('button', { name: /Apply Filter/i }));
    expect(screen.getByRole('alert')).toHaveTextContent(/Alert ID must be a positive integer/i);

    await userEvent.clear(filterInput);
    await userEvent.type(filterInput, '999');
    await userEvent.click(screen.getByRole('button', { name: /Apply Filter/i }));

    await waitFor(() => {
      expect(listSpy).toHaveBeenLastCalledWith(
        { limit: 20, offset: 0, entity_type: 'alert', entity_id: 999 },
        expect.any(AbortSignal),
      );
    });
    expect(screen.getByText(/No audit logs found for Alert #999/i)).toBeInTheDocument();
  });

  it('renders error state when audit API fails', async () => {
    vi.spyOn(client, 'listAuditLogs').mockRejectedValue(
      new client.PayGuardApiError(500, 'INTERNAL_ERROR', 'Failed to query audit logs'),
    );

    render(
      <MemoryRouter>
        <AuditTrailPage />
      </MemoryRouter>,
    );

    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent(/Failed to query audit logs/i);
    });
  });
});
