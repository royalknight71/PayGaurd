import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  exportAlertsCsv,
  getDashboardSummary,
  importTransactionsCsv,
  listAuditLogs,
  PayGuardApiError,
  reviewAlert,
} from './client';

describe('API client', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('parses successful JSON responses', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(
        JSON.stringify({
          total_transactions: 12,
          total_ingestion_batches: 2,
          total_alerts: 3,
          pending_alerts: 3,
          high_and_critical_alerts: 1,
          alerts_by_type: { exact_duplicate: 1, near_duplicate: 1, rule_anomaly: 1 },
          alerts_by_severity: { low: 0, medium: 2, high: 1, critical: 0 },
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    const summary = await getDashboardSummary();
    expect(summary.total_transactions).toBe(12);
    expect(summary.alerts_by_type.exact_duplicate).toBe(1);
  });

  it('throws typed PayGuardApiError for JSON error envelopes', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(
        JSON.stringify({
          error: {
            code: 'INVALID_CSV_HEADER',
            message: 'CSV header does not match required columns',
          },
        }),
        { status: 400, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    const file = new File(['bad'], 'bad.csv', { type: 'text/csv' });
    await expect(importTransactionsCsv(file)).rejects.toMatchObject({
      name: 'PayGuardApiError',
      status: 400,
      code: 'INVALID_CSV_HEADER',
      message: 'CSV header does not match required columns',
    });
  });

  it('handles non-JSON 502 responses without leaking raw HTML', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response('<html>Bad Gateway</html>', {
        status: 502,
        headers: { 'Content-Type': 'text/html' },
      }),
    );

    await expect(getDashboardSummary()).rejects.toMatchObject({
      status: 502,
      code: 'BACKEND_UNAVAILABLE',
      isNetworkError: true,
    });
  });

  it('wraps network failures as PayGuardApiError', async () => {
    vi.spyOn(globalThis, 'fetch').mockRejectedValue(new TypeError('Failed to fetch'));

    try {
      await getDashboardSummary();
      throw new Error('Expected rejection');
    } catch (err) {
      expect(err).toBeInstanceOf(PayGuardApiError);
      expect((err as PayGuardApiError).isNetworkError).toBe(true);
      expect((err as PayGuardApiError).code).toBe('NETWORK_ERROR');
    }
  });

  it('sends multipart FormData without manual Content-Type boundary', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(
        JSON.stringify({
          batch_id: 1,
          status: 'completed',
          replayed: false,
          total_rows: 1,
          accepted_rows: 1,
          rejected_rows: 0,
        }),
        { status: 201, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    const file = new File(['col\nval\n'], 'txns.csv', { type: 'text/csv' });
    await importTransactionsCsv(file);

    const [, init] = fetchSpy.mock.calls[0]!;
    expect(init?.method).toBe('POST');
    expect(init?.body).toBeInstanceOf(FormData);
    expect(init?.headers).toBeUndefined();
  });

  it('posts alert review payloads and lists audit logs', async () => {
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            alert_id: 12,
            previous_status: 'pending',
            status: 'confirmed',
            actor: 'local-reviewer',
            note: 'Verified',
            reviewed_at: '2026-12-20T10:00:00Z',
            replayed: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({ audit_logs: [], limit: 20, offset: 0, total: 0 }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      );

    const reviewRes = await reviewAlert(12, { decision: 'confirmed', note: 'Verified' });
    expect(reviewRes.status).toBe('confirmed');
    expect(fetchSpy.mock.calls[0]![0]).toBe('/api/v1/alerts/12/review');

    const auditRes = await listAuditLogs({ entity_type: 'alert', entity_id: 12, limit: 20, offset: 0 });
    expect(auditRes.audit_logs).toEqual([]);
    expect(fetchSpy.mock.calls[1]![0]).toBe(
      '/api/v1/audit-logs?limit=20&offset=0&entity_type=alert&entity_id=12',
    );
  });

  it('downloads filtered CSV exports and parses 422 JSON errors', async () => {
    vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response('Alert ID,Alert Type\n12,exact_duplicate\n', {
          status: 200,
          headers: {
            'Content-Type': 'text/csv; charset=utf-8',
            'Content-Disposition': 'attachment; filename="payguard-alerts-report.csv"',
            'X-Export-Row-Count': '1',
          },
        }),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            error: {
              code: 'EXPORT_ROW_LIMIT_EXCEEDED',
              message: 'Matching alerts exceed the maximum CSV export limit of 10000 records.',
            },
          }),
          { status: 422, headers: { 'Content-Type': 'application/json' } },
        ),
      );

    const csvRes = await exportAlertsCsv({ status: 'confirmed', search: 'TXN' });
    expect(csvRes.filename).toBe('payguard-alerts-report.csv');
    expect(csvRes.rowCount).toBe(1);

    await expect(exportAlertsCsv({})).rejects.toMatchObject({
      status: 422,
      code: 'EXPORT_ROW_LIMIT_EXCEEDED',
    });
  });
});
