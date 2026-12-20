import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, describe, expect, it, vi } from 'vitest';
import * as client from '../api/client';
import { AlertsPage } from './AlertsPage';

describe('AlertsPage', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('exports CSV with currently applied filters and handles export errors', async () => {
    vi.spyOn(client, 'listAlerts').mockResolvedValue({
      alerts: [],
      limit: 20,
      offset: 0,
      total: 42,
    });

    const exportSpy = vi
      .spyOn(client, 'exportAlertsCsv')
      .mockResolvedValueOnce({
        blob: new Blob(['Alert ID\n1\n'], { type: 'text/csv' }),
        filename: 'payguard-alerts-report.csv',
        rowCount: 42,
      })
      .mockRejectedValueOnce(
        new client.PayGuardApiError(
          422,
          'EXPORT_ROW_LIMIT_EXCEEDED',
          'Matching alerts exceed the maximum CSV export limit of 10000 records.',
        ),
      );

    if (!URL.createObjectURL) {
      Object.defineProperty(URL, 'createObjectURL', {
        writable: true,
        value: vi.fn(() => 'blob:mock-csv'),
      });
    } else {
      vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:mock-csv');
    }
    if (!URL.revokeObjectURL) {
      Object.defineProperty(URL, 'revokeObjectURL', {
        writable: true,
        value: vi.fn(),
      });
    } else {
      vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
    }
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});

    render(
      <MemoryRouter>
        <AlertsPage />
      </MemoryRouter>,
    );

    await waitFor(() => {
      expect(screen.getByText('42')).toBeInTheDocument();
    });

    await userEvent.selectOptions(screen.getByLabelText(/Review Status/i), 'confirmed');
    await userEvent.click(screen.getByRole('button', { name: /Export CSV/i }));

    await waitFor(() => {
      expect(exportSpy).toHaveBeenCalledWith({
        alert_type: undefined,
        severity: undefined,
        status: 'confirmed',
        search: undefined,
      });
    });
    expect(screen.getByText(/Exported 42 matching alert\(s\)/i)).toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: /Export CSV/i }));
    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent(/exceed the maximum CSV export limit/i);
    });
  });

  it('refreshes selected alert and alerts list after completing a review', async () => {
    const pendingAlert = {
      id: 14,
      alert_type: 'exact_duplicate',
      transaction_id: 21,
      related_transaction_id: 22,
      external_transaction_id: 'TXN-DUP-001',
      related_external_transaction_id: 'TXN-DUP-002',
      risk_score: 90,
      severity: 'critical',
      status: 'pending',
      reason: 'Potential duplicate payment.',
      detection_details: {},
      created_at: '2026-12-20T09:00:00Z',
      updated_at: '2026-12-20T09:00:00Z',
    };
    const confirmedAlert = {
      ...pendingAlert,
      status: 'confirmed',
      updated_at: '2026-12-20T10:00:00Z',
    };

    const listSpy = vi
      .spyOn(client, 'listAlerts')
      .mockResolvedValueOnce({ alerts: [pendingAlert], limit: 20, offset: 0, total: 1 })
      .mockResolvedValueOnce({ alerts: [confirmedAlert], limit: 20, offset: 0, total: 1 });
    vi.spyOn(client, 'getAlert').mockResolvedValue(confirmedAlert);
    vi.spyOn(client, 'listAuditLogs').mockResolvedValue({
      audit_logs: [],
      limit: 20,
      offset: 0,
      total: 0,
    });
    vi.spyOn(client, 'reviewAlert').mockResolvedValue({
      alert_id: 14,
      previous_status: 'pending',
      status: 'confirmed',
      actor: 'local-reviewer',
      note: 'Confirmed against voucher',
      reviewed_at: '2026-12-20T10:00:00Z',
      replayed: false,
    });

    render(
      <MemoryRouter>
        <AlertsPage />
      </MemoryRouter>,
    );

    await waitFor(() => {
      expect(screen.getByRole('button', { name: /Inspect alert #14/i })).toBeInTheDocument();
    });

    await userEvent.click(screen.getByRole('button', { name: /Inspect alert #14/i }));
    await userEvent.type(
      screen.getByLabelText(/Review Justification Note/i),
      'Confirmed against voucher',
    );
    await userEvent.click(screen.getByRole('button', { name: /Confirm Alert/i }));
    await userEvent.click(screen.getByRole('button', { name: /Submit Decision/i }));

    await waitFor(() => {
      expect(listSpy).toHaveBeenCalledTimes(2);
    });
    expect(screen.getByText(/Decision finalized: Confirmed/i)).toBeInTheDocument();
  });
});
