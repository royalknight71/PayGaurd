import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, describe, expect, it, vi } from 'vitest';
import * as client from '../api/client';
import { DetectionPage } from './DetectionPage';

describe('DetectionPage', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('does not auto-run detection on load and renders real execution summaries on click', async () => {
    const exactSpy = vi.spyOn(client, 'runExactDetection').mockResolvedValue({
      status: 'completed',
      transactions_scanned: 28,
      duplicate_groups: 2,
      candidate_pairs: 2,
      alerts_created: 1,
      alerts_already_existing: 1,
    });

    render(
      <MemoryRouter>
        <DetectionPage />
      </MemoryRouter>,
    );

    expect(exactSpy).not.toHaveBeenCalled();

    const runButtons = screen.getAllByRole('button', { name: /Run Detection/i });
    await userEvent.click(runButtons[0]!);

    await waitFor(() => {
      expect(screen.getByText('28')).toBeInTheDocument();
    });
    expect(screen.getByText(/New Alerts Created/i)).toBeInTheDocument();
    expect(screen.getByText(/Already Existing/i)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: /Inspect exact duplicate alerts/i })).toBeInTheDocument();
  });

  it('handles 422 workload limit errors and re-enables buttons', async () => {
    vi.spyOn(client, 'runFuzzyDetection').mockRejectedValue(
      new client.PayGuardApiError(
        422,
        'FUZZY_COMPARISON_LIMIT_EXCEEDED',
        'Examined fuzzy candidate comparisons exceed maximum supported limit of 50000 pairs per run',
      ),
    );

    render(
      <MemoryRouter>
        <DetectionPage />
      </MemoryRouter>,
    );

    const runButtons = screen.getAllByRole('button', { name: /Run Detection/i });
    await userEvent.click(runButtons[1]!);

    await waitFor(() => {
      expect(screen.getByText('FUZZY_COMPARISON_LIMIT_EXCEEDED')).toBeInTheDocument();
    });

    for (const btn of screen.getAllByRole('button', { name: /Run Detection/i })) {
      expect(btn).toBeEnabled();
    }
  });
});
