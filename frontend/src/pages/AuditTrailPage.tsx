import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { ArrowRight, FilterX, History, Search } from 'lucide-react';
import {
  getErrorMessage,
  isAbortError,
  listAuditLogs,
  PayGuardApiError,
} from '../api/client';
import { DataTable, type DataTableColumn } from '../components/ui/DataTable';
import { EmptyState } from '../components/ui/EmptyState';
import { ErrorState } from '../components/ui/ErrorState';
import { LoadingState } from '../components/ui/LoadingState';
import { Pagination } from '../components/ui/Pagination';
import { StatusBadge } from '../components/ui/StatusBadge';
import type { AuditLogEntry, AuditLogListResult } from '../types/api';
import { formatAlertStatus, formatTimestamp } from '../utils/formatters';

export function AuditTrailPage() {
  const [alertIdInput, setAlertIdInput] = useState('');
  const [appliedAlertId, setAppliedAlertId] = useState<number | undefined>(undefined);
  const [filterError, setFilterError] = useState<string | null>(null);
  const [limit, setLimit] = useState(20);
  const [offset, setOffset] = useState(0);
  const [reloadToken, setReloadToken] = useState(0);

  const [data, setData] = useState<AuditLogListResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<{ message: string; code?: string } | null>(null);

  const retry = useCallback(() => {
    setReloadToken((t) => t + 1);
  }, []);

  useEffect(() => {
    let active = true;
    const controller = new AbortController();

    async function loadAuditLogs() {
      setLoading(true);
      setError(null);
      try {
        const result = await listAuditLogs(
          {
            limit,
            offset,
            entity_type: 'alert',
            entity_id: appliedAlertId,
          },
          controller.signal,
        );
        if (!active) {
          return;
        }
        setData(result);
      } catch (err) {
        if (!active || isAbortError(err)) {
          return;
        }
        setData(null);
        setError({
          message: getErrorMessage(err, 'Failed to load audit trail records.'),
          code: err instanceof PayGuardApiError ? err.code : undefined,
        });
      } finally {
        if (active) {
          setLoading(false);
        }
      }
    }

    void loadAuditLogs();

    return () => {
      active = false;
      controller.abort();
    };
  }, [limit, offset, appliedAlertId, reloadToken]);

  const handleFilterSubmit = (e: FormEvent) => {
    e.preventDefault();
    const trimmed = alertIdInput.trim();
    if (!trimmed) {
      setFilterError(null);
      setAppliedAlertId(undefined);
      setOffset(0);
      return;
    }

    const parsed = Number(trimmed);
    if (!/^\d+$/.test(trimmed) || !Number.isSafeInteger(parsed) || parsed <= 0) {
      setFilterError('Alert ID must be a positive integer.');
      return;
    }

    setFilterError(null);
    setAppliedAlertId(parsed);
    setOffset(0);
  };

  const resetFilter = () => {
    setAlertIdInput('');
    setAppliedAlertId(undefined);
    setFilterError(null);
    setOffset(0);
  };

  const columns: DataTableColumn<AuditLogEntry>[] = [
    {
      key: 'id',
      header: 'Log ID',
      render: (entry) => (
        <span className="tabular-nums font-semibold text-[#0F172A]">#{entry.id}</span>
      ),
    },
    {
      key: 'entity_id',
      header: 'Alert',
      render: (entry) => (
        <Link
          to={`/alerts?alertId=${entry.entity_id}`}
          className="inline-flex items-center gap-1 font-mono text-xs font-semibold text-[#0D9488] hover:underline"
        >
          <span>Alert #{entry.entity_id}</span>
          <ArrowRight className="h-3 w-3" aria-hidden="true" />
        </Link>
      ),
    },
    {
      key: 'transition',
      header: 'Decision Transition',
      render: (entry) => (
        <div className="flex flex-wrap items-center gap-2">
          {entry.previous_status ? (
            <span className="text-xs text-[#64748B]">
              {formatAlertStatus(entry.previous_status)} →
            </span>
          ) : null}
          {entry.new_status ? (
            <StatusBadge status={entry.new_status} kind="alert" />
          ) : (
            <span className="font-mono text-xs text-[#1E293B]">{entry.action}</span>
          )}
        </div>
      ),
    },
    {
      key: 'note',
      header: 'Review Note',
      render: (entry) => (
        <p className="max-w-md text-xs leading-relaxed text-[#1E293B] whitespace-pre-wrap">
          {entry.note || entry.details}
        </p>
      ),
    },
    {
      key: 'actor',
      header: 'Actor',
      render: (entry) => (
        <div>
          <span className="font-mono text-xs font-medium text-[#0F172A]">{entry.actor}</span>
          <p className="text-[11px] text-[#64748B]">Simulated local reviewer</p>
        </div>
      ),
    },
    {
      key: 'created_at',
      header: 'Reviewed At',
      render: (entry) => (
        <span className="tabular-nums text-xs text-[#64748B] whitespace-nowrap">
          {formatTimestamp(entry.created_at)}
        </span>
      ),
    },
  ];

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1
            id="main-content"
            tabIndex={-1}
            className="text-xl font-semibold tracking-tight text-[#0F172A] sm:text-2xl"
          >
            Audit Trail
          </h1>
          <p className="mt-0.5 text-xs text-[#64748B] sm:text-sm">
            Read-only, append-only review history recorded atomically in PostgreSQL alongside alert
            state transitions.
          </p>
        </div>

        {data ? (
          <p className="tabular-nums text-xs font-medium text-[#64748B]">
            <span className="font-semibold text-[#1E293B]">
              {data.total.toLocaleString('en-IN')}
            </span>{' '}
            audit entries
          </p>
        ) : null}
      </div>

      <section aria-label="Audit log filter" className="rounded-xl border border-[#E2E8F0] bg-white p-4">
        <form onSubmit={handleFilterSubmit} className="flex flex-wrap items-end gap-3">
          <div className="w-full sm:w-64">
            <label
              htmlFor="audit-alert-id-filter"
              className="block text-[11px] font-semibold tracking-wide text-[#64748B] uppercase"
            >
              Filter by Alert ID
            </label>
            <div className="relative mt-1">
              <Search
                className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-[#64748B]"
                aria-hidden="true"
              />
              <input
                id="audit-alert-id-filter"
                type="text"
                inputMode="numeric"
                value={alertIdInput}
                onChange={(e) => {
                  setAlertIdInput(e.target.value);
                  setFilterError(null);
                }}
                placeholder="e.g. 12"
                className="min-h-9 w-full rounded-lg border border-[#E2E8F0] bg-[#F8FAFC] pr-3 pl-9 text-sm text-[#1E293B] placeholder:text-[#64748B] focus:bg-white"
              />
            </div>
          </div>

          <button
            type="submit"
            className="inline-flex min-h-9 items-center rounded-lg bg-[#0F172A] px-3.5 py-1.5 text-xs font-semibold text-white transition-colors duration-150 hover:bg-slate-800"
          >
            Apply Filter
          </button>

          {appliedAlertId !== undefined || alertIdInput ? (
            <button
              type="button"
              onClick={resetFilter}
              className="inline-flex min-h-9 items-center gap-1 rounded-lg border border-[#E2E8F0] bg-white px-2.5 py-1.5 text-xs font-medium text-[#1E293B] hover:bg-slate-50"
            >
              <FilterX className="h-3.5 w-3.5" aria-hidden="true" />
              <span>Clear</span>
            </button>
          ) : null}

          <p className="ml-auto text-[11px] text-[#64748B]">
            MVP limitation: entries reflect simulated <code className="font-mono">local-reviewer</code> actions (no authentication).
          </p>
        </form>
        {filterError ? (
          <p role="alert" className="mt-2 text-xs font-medium text-rose-600">
            {filterError}
          </p>
        ) : null}
      </section>

      <section aria-labelledby="audit-table-heading" className="space-y-3">
        <h2 id="audit-table-heading" className="visually-hidden">
          Audit trail records
        </h2>

        {loading ? (
          <LoadingState label="Loading audit trail…" />
        ) : error ? (
          <ErrorState
            title="Unable to load audit trail"
            message={error.message}
            code={error.code}
            onRetry={retry}
          />
        ) : data && data.audit_logs.length === 0 ? (
          <EmptyState
            icon={<History className="h-6 w-6" />}
            title={
              appliedAlertId !== undefined
                ? `No audit logs found for Alert #${appliedAlertId}`
                : 'No audit trail entries yet'
            }
            description={
              appliedAlertId !== undefined
                ? 'This alert has not been reviewed yet or does not exist.'
                : 'Confirm or dismiss a pending alert on the Alerts page to record an audit log entry.'
            }
            action={
              appliedAlertId !== undefined ? (
                <button
                  type="button"
                  onClick={resetFilter}
                  className="rounded-lg border border-[#E2E8F0] bg-white px-3 py-1.5 text-xs font-semibold text-[#1E293B] hover:bg-slate-50"
                >
                  Show All Entries
                </button>
              ) : undefined
            }
          />
        ) : data ? (
          <>
            <DataTable
              compact
              caption="Read-only alert review audit trail"
              regionLabelId="audit-table-heading"
              columns={columns}
              rows={data.audit_logs}
              getRowKey={(entry) => entry.id}
            />
            <Pagination
              total={data.total}
              limit={data.limit}
              offset={data.offset}
              onPageChange={setOffset}
              onLimitChange={(nextLimit) => {
                setLimit(nextLimit);
                setOffset(0);
              }}
            />
          </>
        ) : null}
      </section>
    </div>
  );
}
