import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import * as client from '../../api/client';
import type { Alert } from '../../types/api';
import { AlertDetailsDialog } from './AlertDetailsDialog';

function makePendingAlert(overrides: Partial<Alert> = {}): Alert {
  return {
    id: 14,
    alert_type: 'rule_anomaly',
    transaction_id: 29,
    external_transaction_id: 'TXN-ANO-009',
    rule_code: 'UNUSUAL_PAYMENT_AMOUNT',
    risk_score: 70,
    severity: 'high',
    status: 'pending',
    reason: 'Potential unusual payment amount: exceeds 3x historical median.',
    detection_details: {
      algorithm: 'vendor_historical_median',
      rule_code: 'UNUSUAL_PAYMENT_AMOUNT',
      vendor_id: 'VND-702',
      currency: 'INR',
      current_amount_minor: 5000000,
      historical_median_minor: 1000000,
      historical_payment_count: 5,
      display_amount_ratio: 5,
      amount_multiplier: 5,
      risk_assessment: {
        policy_version: 'risk_policy_v1',
        raw_score: 70,
        final_score: 70,
        clamped: false,
        severity: 'high',
        factors: [
          {
            code: 'AMOUNT_BASE',
            description: 'Payment amount is at least 3x historical median',
            configured_weight: 55,
            awarded_points: 55,
          },
          {
            code: 'HIGH_AMOUNT_RATIO',
            description: 'Payment amount is at least 5x historical median',
            configured_weight: 15,
            awarded_points: 15,
          },
        ],
      },
    },
    created_at: '2026-12-17T10:00:00Z',
    updated_at: '2026-12-17T10:00:00Z',
    ...overrides,
  };
}

describe('AlertDetailsDialog', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('renders explainable risk assessment factors for Day 5 alerts', async () => {
    vi.spyOn(client, 'listAuditLogs').mockResolvedValue({
      audit_logs: [],
      limit: 20,
      offset: 0,
      total: 0,
    });

    render(<AlertDetailsDialog alert={makePendingAlert()} onClose={vi.fn()} />);

    expect(screen.getByText('risk_policy_v1')).toBeInTheDocument();
    expect(screen.getByText('AMOUNT_BASE')).toBeInTheDocument();
    expect(screen.getByText('HIGH_AMOUNT_RATIO')).toBeInTheDocument();
    expect(screen.getByText('₹50,000.00')).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByText(/No review audit entries recorded/i)).toBeInTheDocument();
    });
  });

  it('handles legacy pre-Day 5 alerts and missing optional fields without crashing', async () => {
    vi.spyOn(client, 'listAuditLogs').mockResolvedValue({
      audit_logs: [],
      limit: 20,
      offset: 0,
      total: 0,
    });

    const legacyAlert: Alert = {
      id: 1,
      alert_type: 'exact_duplicate',
      transaction_id: 8,
      external_transaction_id: 'TXN-DUP-001',
      risk_score: 80,
      severity: 'high',
      status: 'pending',
      reason: 'Potential duplicate payment.',
      detection_details: null,
      created_at: '2026-12-15T05:27:13Z',
      updated_at: '2026-12-15T05:27:13Z',
    };

    render(<AlertDetailsDialog alert={legacyAlert} onClose={vi.fn()} />);

    expect(screen.getByText('Stored Score: 80/100 (high)')).toBeInTheDocument();
    expect(screen.getByText(/legacy pre-Day 5 provisional scoring policy/i)).toBeInTheDocument();
    expect(screen.getByText('None (single-transaction rule)')).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByText(/No review audit entries recorded/i)).toBeInTheDocument();
    });
  });

  it('requires a non-empty review note and supports confirmation before submitting pending alert review', async () => {
    vi.spyOn(client, 'listAuditLogs').mockResolvedValue({
      audit_logs: [],
      limit: 20,
      offset: 0,
      total: 0,
    });
    const reviewSpy = vi.spyOn(client, 'reviewAlert').mockResolvedValue({
      alert_id: 14,
      previous_status: 'pending',
      status: 'confirmed',
      actor: 'local-reviewer',
      note: 'Verified duplicate disbursement in ERP.',
      reviewed_at: '2026-12-20T10:15:00Z',
      replayed: false,
    });
    const onAlertReviewed = vi.fn();

    render(
      <AlertDetailsDialog
        alert={makePendingAlert()}
        onClose={vi.fn()}
        onAlertReviewed={onAlertReviewed}
      />,
    );

    await userEvent.click(screen.getByRole('button', { name: /Confirm Alert/i }));
    expect(screen.getByText(/A review note is required/i)).toBeInTheDocument();
    expect(reviewSpy).not.toHaveBeenCalled();

    const noteInput = screen.getByLabelText(/Review Justification Note/i);
    await userEvent.type(noteInput, '   Verified duplicate disbursement in ERP.   ');
    await userEvent.click(screen.getByRole('button', { name: /Confirm Alert/i }));

    expect(screen.getByText(/Confirm Final Review Submission/i)).toBeInTheDocument();
    expect(screen.getByText('#14')).toBeInTheDocument();
    expect(screen.getByText(/Review decisions are final in this MVP/i)).toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: /Submit Decision/i }));

    await waitFor(() => {
      expect(reviewSpy).toHaveBeenCalledWith(14, {
        decision: 'confirmed',
        note: 'Verified duplicate disbursement in ERP.',
      });
    });
    expect(onAlertReviewed).toHaveBeenCalledWith(14, expect.objectContaining({ status: 'confirmed' }));
    expect(screen.getByText(/Alert #14 marked as Confirmed/i)).toBeInTheDocument();
  });

  it('preserves entered note on request failure and refreshes alert on 409 conflict', async () => {
    vi.spyOn(client, 'listAuditLogs').mockResolvedValue({
      audit_logs: [],
      limit: 20,
      offset: 0,
      total: 0,
    });
    vi.spyOn(client, 'reviewAlert')
      .mockRejectedValueOnce(new client.PayGuardApiError(500, 'INTERNAL_ERROR', 'Temporary DB error'))
      .mockRejectedValueOnce(new client.PayGuardApiError(409, 'REVIEW_CONFLICT', 'Conflict'));
    const onRefreshAlert = vi.fn();

    render(
      <AlertDetailsDialog
        alert={makePendingAlert()}
        onClose={vi.fn()}
        onRefreshAlert={onRefreshAlert}
      />,
    );

    const noteInput = screen.getByLabelText(/Review Justification Note/i);
    await userEvent.type(noteInput, 'Keep this note on failure');

    await userEvent.click(screen.getByRole('button', { name: /Dismiss Alert/i }));
    await userEvent.click(screen.getByRole('button', { name: /Submit Decision/i }));

    await waitFor(() => {
      expect(screen.getByText(/Temporary DB error/i)).toBeInTheDocument();
    });
    expect((screen.getByLabelText(/Review Justification Note/i) as HTMLTextAreaElement).value).toBe(
      'Keep this note on failure',
    );

    await userEvent.click(screen.getByRole('button', { name: /Submit Decision/i }));

    await waitFor(() => {
      expect(onRefreshAlert).toHaveBeenCalledWith(14);
    });
    expect(screen.getByText(/already finalized with a different decision or note/i)).toBeInTheDocument();
  });

  it('hides review actions on terminal alerts and renders persisted review audit history', async () => {
    vi.spyOn(client, 'listAuditLogs').mockResolvedValue({
      audit_logs: [
        {
          id: 9,
          entity_type: 'alert',
          entity_id: 14,
          action: 'alert_review',
          actor: 'local-reviewer',
          previous_status: 'pending',
          new_status: 'confirmed',
          note: 'Matched duplicate invoice payout.',
          details: '{"previous_status":"pending","new_status":"confirmed","note":"Matched duplicate invoice payout."}',
          created_at: '2026-12-20T10:05:00Z',
        },
      ],
      limit: 20,
      offset: 0,
      total: 1,
    });

    render(
      <AlertDetailsDialog
        alert={makePendingAlert({ status: 'confirmed' })}
        onClose={vi.fn()}
      />,
    );

    expect(screen.queryByRole('button', { name: /Confirm Alert/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Dismiss Alert/i })).not.toBeInTheDocument();
    expect(screen.getByText(/Decision finalized: Confirmed/i)).toBeInTheDocument();

    await waitFor(() => {
      expect(screen.getByText('Matched duplicate invoice payout.')).toBeInTheDocument();
    });
    expect(screen.getByText(/Pending Review → Confirmed/i)).toBeInTheDocument();
    expect(screen.getByText('local-reviewer')).toBeInTheDocument();
  });
});
