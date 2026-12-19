import { AlertCircle, CheckCircle2, Info } from 'lucide-react';
import type { ImportResult } from '../../types/api';
import { StatusBadge } from '../ui/StatusBadge';

export interface IngestionResultPanelProps {
  result: ImportResult;
}

export function IngestionResultPanel({ result }: IngestionResultPanelProps) {
  const errors = result.errors ?? [];

  return (
    <section
      aria-labelledby="ingestion-outcome-heading"
      aria-live="polite"
      className="rounded-xl border border-[#E2E8F0] bg-white p-5"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          {result.replayed ? (
            <Info className="h-4 w-4 text-[#0D9488]" aria-hidden="true" />
          ) : (
            <CheckCircle2 className="h-4 w-4 text-emerald-600" aria-hidden="true" />
          )}
          <h2 id="ingestion-outcome-heading" className="text-sm font-semibold text-[#1E293B]">
            Ingestion Outcome — Batch #{result.batch_id}
          </h2>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <StatusBadge status={result.status} kind="batch" />
          {result.replayed ? <StatusBadge status="replayed" kind="replay" /> : null}
        </div>
      </div>

      <dl className="mt-3.5 grid grid-cols-2 gap-3 sm:grid-cols-4">
        <div className="rounded-lg border border-[#E2E8F0] bg-[#F8FAFC] px-3.5 py-2.5">
          <dt className="text-[11px] font-medium text-[#64748B] uppercase">Batch ID</dt>
          <dd className="tabular-nums mt-1 text-lg font-semibold text-[#1E293B]">
            #{result.batch_id}
          </dd>
        </div>
        <div className="rounded-lg border border-[#E2E8F0] bg-[#F8FAFC] px-3.5 py-2.5">
          <dt className="text-[11px] font-medium text-[#64748B] uppercase">Total Rows</dt>
          <dd className="tabular-nums mt-1 text-lg font-semibold text-[#1E293B]">
            {result.total_rows.toLocaleString('en-IN')}
          </dd>
        </div>
        <div className="rounded-lg border border-emerald-200 bg-emerald-50/60 px-3.5 py-2.5">
          <dt className="text-[11px] font-medium text-emerald-800 uppercase">Accepted</dt>
          <dd className="tabular-nums mt-1 text-lg font-semibold text-emerald-900">
            {result.accepted_rows.toLocaleString('en-IN')}
          </dd>
        </div>
        <div className="rounded-lg border border-amber-200 bg-amber-50/60 px-3.5 py-2.5">
          <dt className="text-[11px] font-medium text-amber-800 uppercase">Rejected</dt>
          <dd className="tabular-nums mt-1 text-lg font-semibold text-amber-900">
            {result.rejected_rows.toLocaleString('en-IN')}
          </dd>
        </div>
      </dl>

      {result.replayed ? (
        <div className="mt-3.5 flex items-start gap-2.5 rounded-lg border border-teal-200 bg-teal-50/70 px-3.5 py-2.5 text-xs text-teal-950">
          <Info className="mt-0.5 h-4 w-4 shrink-0 text-[#0D9488]" aria-hidden="true" />
          <p>
            Identical file bytes matched an existing ingestion batch (SHA-256 idempotency). No new
            transactions were inserted. Historical row-level error arrays are not reconstructed for
            replayed uploads.
          </p>
        </div>
      ) : null}

      {!result.replayed && result.errors_truncated ? (
        <div className="mt-3.5 flex items-start gap-2.5 rounded-lg border border-amber-200 bg-amber-50 px-3.5 py-2.5 text-xs text-amber-950">
          <AlertCircle className="mt-0.5 h-4 w-4 shrink-0 text-amber-700" aria-hidden="true" />
          <p>
            Row-level errors were truncated to the first {errors.length} records. Total rejected
            rows in this batch: {result.rejected_rows.toLocaleString('en-IN')}.
          </p>
        </div>
      ) : null}

      {!result.replayed && errors.length > 0 ? (
        <div className="mt-4">
          <h3 id="rejected-records-heading" className="text-xs font-semibold text-[#1E293B]">
            Rejected Records ({errors.length}
            {result.errors_truncated ? '+' : ''})
          </h3>
          <div
            tabIndex={0}
            role="region"
            aria-labelledby="rejected-records-heading"
            className="table-scroll-region mt-2 max-h-64 overflow-y-auto rounded-lg border border-[#E2E8F0]"
          >
            <table className="min-w-full border-collapse text-left text-xs">
              <caption className="visually-hidden">Rejected CSV records</caption>
              <thead className="sticky top-0 border-b border-[#E2E8F0] bg-[#F8FAFC] font-semibold text-[#64748B] uppercase">
                <tr>
                  <th scope="col" className="px-3 py-2">
                    Record #
                  </th>
                  <th scope="col" className="px-3 py-2">
                    Field
                  </th>
                  <th scope="col" className="px-3 py-2">
                    Error Code
                  </th>
                  <th scope="col" className="px-3 py-2">
                    Message
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[#E2E8F0]/80 bg-white">
                {errors.map((err, idx) => (
                  <tr key={`${err.record_number}-${err.code}-${idx}`} className="hover:bg-slate-50">
                    <td className="tabular-nums px-3 py-2 font-medium text-[#1E293B]">
                      {err.record_number}
                    </td>
                    <td className="px-3 py-2 font-mono text-[#1E293B]">{err.field}</td>
                    <td className="px-3 py-2">
                      <span className="rounded bg-rose-50 px-1.5 py-0.5 font-mono text-[11px] font-medium text-rose-800">
                        {err.code}
                      </span>
                    </td>
                    <td className="px-3 py-2 text-[#64748B]">{err.message}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : null}
    </section>
  );
}
