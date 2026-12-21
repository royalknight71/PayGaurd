import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AppRoutes } from './App';
import * as client from './api/client';

describe('AppRoutes lazy navigation', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('renders lazy-loaded routes and navigates across pages without breaking', async () => {
    vi.spyOn(client, 'checkBackendReadiness').mockResolvedValue({
      backendReachable: true,
      databaseConnected: true,
      statusLabel: 'connected',
      detail: 'API & PostgreSQL connected',
    });
    vi.spyOn(client, 'getDashboardSummary').mockResolvedValue({
      total_transactions: 5,
      total_ingestion_batches: 1,
      total_alerts: 1,
      pending_alerts: 1,
      confirmed_alerts: 0,
      dismissed_alerts: 0,
      high_and_critical_alerts: 1,
      alerts_by_type: { exact_duplicate: 1, near_duplicate: 0, rule_anomaly: 0 },
      alerts_by_severity: { low: 0, medium: 0, high: 1, critical: 0 },
    });
    vi.spyOn(client, 'listAlerts').mockResolvedValue({
      alerts: [],
      limit: 20,
      offset: 0,
      total: 0,
    });
    vi.spyOn(client, 'listIngestionBatches').mockResolvedValue({
      batches: [],
      limit: 20,
      offset: 0,
      total: 0,
    });
    vi.spyOn(client, 'listAuditLogs').mockResolvedValue({
      audit_logs: [],
      limit: 20,
      offset: 0,
      total: 0,
    });

    render(
      <MemoryRouter initialEntries={['/']}>
        <AppRoutes />
      </MemoryRouter>,
    );

    await waitFor(
      () => {
        expect(
          screen.getByRole('heading', { level: 1, name: 'Risk Monitoring Overview' }),
        ).toBeInTheDocument();
      },
      { timeout: 25000 },
    );

    await userEvent.click(screen.getByRole('link', { name: 'Audit Trail' }));
    await waitFor(
      () => {
        expect(screen.getByRole('heading', { level: 1, name: 'Audit Trail' })).toBeInTheDocument();
      },
      { timeout: 15000 },
    );

    await userEvent.click(screen.getByRole('link', { name: 'Detection Center' }));
    await waitFor(
      () => {
        expect(
          screen.getByRole('heading', { level: 1, name: 'Detection Center' }),
        ).toBeInTheDocument();
      },
      { timeout: 15000 },
    );
  }, 45000);

  it('renders NotFoundPage for unknown routes', async () => {
    vi.spyOn(client, 'checkBackendReadiness').mockResolvedValue({
      backendReachable: true,
      databaseConnected: true,
      statusLabel: 'connected',
      detail: 'API & PostgreSQL connected',
    });

    render(
      <MemoryRouter initialEntries={['/non-existent-route']}>
        <AppRoutes />
      </MemoryRouter>,
    );

    await waitFor(
      () => {
        expect(screen.getByRole('heading', { name: /Page not found/i })).toBeInTheDocument();
      },
      { timeout: 15000 },
    );
  }, 20000);
});
