import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Alert } from '../../types/api';
import { AlertDetailsDialog } from './AlertDetailsDialog';

describe('AlertDetailsDialog', () => {
  it('renders explainable risk assessment factors for Day 5 alerts', () => {
    const alert: Alert = {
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
    };

    render(<AlertDetailsDialog alert={alert} onClose={vi.fn()} />);

    expect(screen.getByText('risk_policy_v1')).toBeInTheDocument();
    expect(screen.getByText('AMOUNT_BASE')).toBeInTheDocument();
    expect(screen.getByText('HIGH_AMOUNT_RATIO')).toBeInTheDocument();
    expect(screen.getByText('₹50,000.00')).toBeInTheDocument();
  });

  it('handles legacy pre-Day 5 alerts and missing optional fields without crashing', () => {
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
  });
});
