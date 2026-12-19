import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { IngestionResultPanel } from './IngestionResultPanel';

describe('IngestionResultPanel', () => {
  it('renders fresh upload counts, rejected row errors, and truncation notice', () => {
    render(
      <IngestionResultPanel
        result={{
          batch_id: 4,
          status: 'completed',
          replayed: false,
          total_rows: 120,
          accepted_rows: 18,
          rejected_rows: 102,
          errors_truncated: true,
          errors: [
            {
              record_number: 4,
              field: 'amount',
              code: 'INVALID_AMOUNT',
              message: 'Payment amount must be positive',
            },
          ],
        }}
      />,
    );

    expect(screen.getByText('Ingestion Outcome — Batch #4')).toBeInTheDocument();
    expect(screen.getByText('120')).toBeInTheDocument();
    expect(screen.getByText('18')).toBeInTheDocument();
    expect(screen.getByText('102')).toBeInTheDocument();
    expect(screen.getByText(/Row-level errors were truncated/i)).toBeInTheDocument();
    expect(screen.getByText('INVALID_AMOUNT')).toBeInTheDocument();
    expect(screen.getByText('Payment amount must be positive')).toBeInTheDocument();
  });

  it('renders replayed upload clearly without fabricating row-level errors', () => {
    render(
      <IngestionResultPanel
        result={{
          batch_id: 2,
          status: 'completed',
          replayed: true,
          total_rows: 9,
          accepted_rows: 2,
          rejected_rows: 7,
        }}
      />,
    );

    expect(screen.getByText('Idempotent Replay')).toBeInTheDocument();
    expect(
      screen.getByText(/Historical row-level error arrays are not reconstructed/i),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Rejected Records/i)).not.toBeInTheDocument();
  });
});
