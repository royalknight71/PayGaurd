import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, describe, expect, it, vi } from 'vitest';
import * as client from '../api/client';
import { OverviewPage } from './OverviewPage';

describe('OverviewPage', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('shows loading state and then renders real backend summary stats', async () => {
    vi.spyOn(client, 'getDashboardSummary').mockResolvedValue({
      total_transactions: 35,
      total_ingestion_batches: 4,
      total_alerts: 6,
      pending_alerts: 3,
      confirmed_alerts: 2,
      dismissed_alerts: 1,
      high_and_critical_alerts: 3,
      alerts_by_type: { exact_duplicate: 2, near_duplicate: 2, rule_anomaly: 2 },
      alerts_by_severity: { low: 0, medium: 3, high: 2, critical: 1 },
    });
    vi.spyOn(client, 'listAlerts').mockResolvedValue({
      alerts: [],
      limit: 5,
      offset: 0,
      total: 0,
    });
    vi.spyOn(client, 'listIngestionBatches').mockResolvedValue({
      batches: [],
      limit: 5,
      offset: 0,
      total: 0,
    });

    render(
      <MemoryRouter>
        <OverviewPage />
      </MemoryRouter>,
    );

    expect(screen.getByRole('status')).toBeInTheDocument();

    await waitFor(() => {
      expect(screen.getByText('35')).toBeInTheDocument();
    });
    expect(screen.getByText('Total Transactions')).toBeInTheDocument();
    expect(screen.getByText('High & Critical')).toBeInTheDocument();
    expect(screen.getByText('Confirmed Findings')).toBeInTheDocument();
    expect(screen.getByText('Dismissed Alerts')).toBeInTheDocument();
  });

  it('renders error state instead of fabricated zeros when backend fails, and supports retry', async () => {
    const summarySpy = vi
      .spyOn(client, 'getDashboardSummary')
      .mockRejectedValueOnce(new client.PayGuardApiError(0, 'NETWORK_ERROR', 'Backend unreachable', true))
      .mockResolvedValueOnce({
        total_transactions: 10,
        total_ingestion_batches: 1,
        total_alerts: 0,
        pending_alerts: 0,
        confirmed_alerts: 0,
        dismissed_alerts: 0,
        high_and_critical_alerts: 0,
        alerts_by_type: { exact_duplicate: 0, near_duplicate: 0, rule_anomaly: 0 },
        alerts_by_severity: { low: 0, medium: 0, high: 0, critical: 0 },
      });
    vi.spyOn(client, 'listAlerts').mockResolvedValue({ alerts: [], limit: 5, offset: 0, total: 0 });
    vi.spyOn(client, 'listIngestionBatches').mockResolvedValue({ batches: [], limit: 5, offset: 0, total: 0 });

    render(
      <MemoryRouter>
        <OverviewPage />
      </MemoryRouter>,
    );

    await waitFor(() => {
      expect(screen.getByRole('alert')).toBeInTheDocument();
    });
    expect(screen.queryByText('Total Transactions')).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: /Retry/i }));

    await waitFor(() => {
      expect(screen.getByText('10')).toBeInTheDocument();
    });
    expect(summarySpy).toHaveBeenCalledTimes(2);
  });
});
