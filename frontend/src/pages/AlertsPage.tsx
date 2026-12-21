import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { useSearchParams } from 'react-router-dom';
import { Download, Eye, FilterX, Search } from 'lucide-react';
import {
  exportAlertsCsv,
  getAlert,
  getErrorMessage,
  isAbortError,
  listAlerts,
  PayGuardApiError,
} from '../api/client';
import { AlertDetailsDialog } from '../components/features/AlertDetailsDialog';
import { DataTable, type DataTableColumn } from '../components/ui/DataTable';
import { EmptyState } from '../components/ui/EmptyState';
import { ErrorState } from '../components/ui/ErrorState';
import { LoadingState } from '../components/ui/LoadingState';
import { Pagination } from '../components/ui/Pagination';
import { SeverityBadge } from '../components/ui/SeverityBadge';
import { StatusBadge } from '../components/ui/StatusBadge';
import type { Alert, AlertListResult } from '../types/api';
import { formatAlertType, formatTimestamp } from '../utils/formatters';

function getScoreBarColor(severity: string): string {
  switch (severity.toLowerCase()) {
    case 'critical':
      return 'bg-rose-600';
    case 'high':
      return 'bg-orange-500';
    case 'medium':
      return 'bg-amber-500';
    case 'low':
    default:
      return 'bg-sky-600';
  }
}

export function AlertsPage() {
  const [searchParams, setSearchParams] = useSearchParams();

  const [alertType, setAlertType] = useState(() => searchParams.get('alert_type') ?? '');
  const [severity, setSeverity] = useState(() => searchParams.get('severity') ?? '');
  const [status, setStatus] = useState(() => searchParams.get('status') ?? '');
  const [searchInput, setSearchInput] = useState(() => searchParams.get('search') ?? '');
  const [appliedSearch, setAppliedSearch] = useState(() => searchParams.get('search') ?? '');
  const [limit, setLimit] = useState(20);
  const [offset, setOffset] = useState(0);
  const [reloadToken, setReloadToken] = useState(0);

  const [data, setData] = useState<AlertListResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<{ message: string; code?: string } | null>(null);

  const [selectedAlert, setSelectedAlert] = useState<Alert | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null);
  const [exporting, setExporting] = useState(false);
  const [exportError, setExportError] = useState<string | null>(null);
  const [exportSuccess, setExportSuccess] = useState<string | null>(null);

  const retry = useCallback(() => {
    setReloadToken((t) => t + 1);
  }, []);

  const refreshAlertDetail = useCallback(async (alertId: number) => {
    try {
      const latest = await getAlert(alertId);
      setSelectedAlert(latest);
      setReloadToken((t) => t + 1);
    } catch (err) {
      if (!isAbortError(err)) {
        setDetailError(getErrorMessage(err, 'Unable to refresh alert details.'));
      }
    }
  }, []);

  const handleAlertReviewed = useCallback(
    async (alertId: number) => {
      await refreshAlertDetail(alertId);
    },
    [refreshAlertDetail],
  );

  const handleExportCsv = useCallback(async () => {
    if (exporting) {
      return;
    }
    setExporting(true);
    setExportError(null);
    setExportSuccess(null);

    try {
      const { blob, filename, rowCount } = await exportAlertsCsv({
        alert_type: alertType || undefined,
        severity: severity || undefined,
        status: status || undefined,
        search: appliedSearch || undefined,
      });

      const objectUrl = URL.createObjectURL(blob);
      const anchor = document.createElement('a');
      anchor.href = objectUrl;
      anchor.download = filename;
      document.body.appendChild(anchor);
      anchor.click();
      document.body.removeChild(anchor);
      URL.revokeObjectURL(objectUrl);

      setExportSuccess(
        rowCount !== undefined
          ? `Exported ${rowCount.toLocaleString('en-IN')} matching alert(s) to ${filename}.`
          : `Exported matching alerts to ${filename}.`,
      );
    } catch (err) {
      if (!isAbortError(err)) {
        setExportError(getErrorMessage(err, 'Failed to export filtered CSV report.'));
      }
    } finally {
      setExporting(false);
    }
  }, [exporting, alertType, severity, status, appliedSearch]);

  useEffect(() => {
    let active = true;
    const controller = new AbortController();

    async function loadAlerts() {
      setLoading(true);
      setError(null);
      try {
        const result = await listAlerts(
          {
            limit,
            offset,
            alert_type: alertType || undefined,
            severity: severity || undefined,
            status: status || undefined,
            search: appliedSearch || undefined,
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
          message: getErrorMessage(err, 'Failed to load alerts.'),
          code: err instanceof PayGuardApiError ? err.code : undefined,
        });
      } finally {
        if (active) {
          setLoading(false);
        }
      }
    }

    void loadAlerts();

    return () => {
      active = false;
      controller.abort();
    };
  }, [limit, offset, alertType, severity, status, appliedSearch, reloadToken]);

  const alertIdParam = searchParams.get('alertId');
  useEffect(() => {
    if (!alertIdParam) {
      return;
    }
    const parsedId = Number(alertIdParam);
    if (!Number.isInteger(parsedId) || parsedId <= 0) {
      return;
    }

    const fromPage = data?.alerts.find((a) => a.id === parsedId);
    if (fromPage) {
      setSelectedAlert(fromPage);
      setDetailError(null);
      setDetailLoading(false);
      return;
    }

    let active = true;
    const controller = new AbortController();
    setDetailLoading(true);
    setDetailError(null);

    getAlert(parsedId, controller.signal)
      .then((alert) => {
        if (active) {
          setSelectedAlert(alert);
        }
      })
      .catch((err) => {
        if (active && !isAbortError(err)) {
          setDetailError(getErrorMessage(err, 'Unable to load the requested alert details.'));
        }
      })
      .finally(() => {
        if (active) {
          setDetailLoading(false);
        }
      });

    return () => {
      active = false;
      controller.abort();
    };
  }, [alertIdParam, data]);

  const handleCloseDetail = () => {
    setSelectedAlert(null);
    setDetailError(null);
    setDetailLoading(false);
    if (searchParams.has('alertId')) {
      const next = new URLSearchParams(searchParams);
      next.delete('alertId');
      setSearchParams(next, { replace: true });
    }
  };

  const resetFilters = () => {
    setAlertType('');
    setSeverity('');
    setStatus('');
    setSearchInput('');
    setAppliedSearch('');
    setOffset(0);
    setExportError(null);
    setExportSuccess(null);
    setSearchParams({}, { replace: true });
  };

  const handleSearchSubmit = (e: FormEvent) => {
    e.preventDefault();
    setOffset(0);
    setExportError(null);
    setExportSuccess(null);
    setAppliedSearch(searchInput.trim());
  };

  const hasActiveFilters = Boolean(alertType || severity || status || appliedSearch);

  const columns: DataTableColumn<Alert>[] = [
    {
      key: 'id',
      header: 'ID',
      render: (alert) => (
        <span className="tabular-nums font-semibold text-[#0F172A]">#{alert.id}</span>
      ),
    },
    {
      key: 'alert_type',
      header: 'Alert Type',
      render: (alert) => (
        <div>
          <span className="font-medium text-[#1E293B]">{formatAlertType(alert.alert_type)}</span>
          {alert.rule_code ? (
            <p className="font-mono text-[11px] text-[#64748B]">{alert.rule_code}</p>
          ) : null}
        </div>
      ),
    },
    {
      key: 'refs',
      header: 'Transaction References',
      render: (alert) => (
        <div className="space-y-0.5">
          <p className="font-mono text-xs font-medium text-[#0F172A]">
            {alert.external_transaction_id}
          </p>
          {alert.related_external_transaction_id ? (
            <p className="font-mono text-[11px] text-[#64748B]">
              vs. {alert.related_external_transaction_id}
            </p>
          ) : (
            <p className="text-[11px] text-slate-400">Single transaction</p>
          )}
        </div>
      ),
    },
    {
      key: 'risk_score',
      header: 'Risk Score',
      render: (alert) => {
        const clampedScore = Math.max(0, Math.min(100, alert.risk_score));
        return (
          <div className="flex items-center gap-2.5">
            <span className="tabular-nums w-7 text-sm font-semibold text-[#0F172A]">
              {alert.risk_score}
            </span>
            <div
              className="hidden h-1.5 w-12 overflow-hidden rounded-full bg-slate-200 sm:block"
              aria-hidden="true"
            >
              <div
                className={`h-full rounded-full ${getScoreBarColor(alert.severity)}`}
                style={{ width: `${clampedScore}%` }}
              />
            </div>
          </div>
        );
      },
    },
    {
      key: 'severity',
      header: 'Severity',
      render: (alert) => <SeverityBadge severity={alert.severity} />,
    },
    {
      key: 'status',
      header: 'Status',
      render: (alert) => <StatusBadge status={alert.status} kind="alert" />,
    },
    {
      key: 'reason',
      header: 'Reason',
      render: (alert) => (
        <p className="line-clamp-2 max-w-xs text-xs leading-relaxed text-[#64748B]">
          {alert.reason}
        </p>
      ),
    },
    {
      key: 'created_at',
      header: 'Created',
      render: (alert) => (
        <span className="tabular-nums text-xs text-[#64748B] whitespace-nowrap">
          {formatTimestamp(alert.created_at)}
        </span>
      ),
    },
    {
      key: 'actions',
      header: 'Evidence',
      align: 'right',
      render: (alert) => (
        <button
          type="button"
          onClick={(e) => {
            e.stopPropagation();
            setDetailError(null);
            setSelectedAlert(alert);
          }}
          aria-label={`Inspect alert #${alert.id}`}
          className="inline-flex min-h-8 items-center gap-1 rounded-lg border border-[#E2E8F0] bg-white px-2.5 py-1 text-xs font-medium text-[#1E293B] transition-colors duration-150 hover:border-teal-300 hover:bg-teal-50/50 hover:text-[#0D9488]"
        >
          <Eye className="h-3.5 w-3.5" aria-hidden="true" />
          <span>Inspect</span>
        </button>
      ),
    },
  ];

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 id="main-content" tabIndex={-1} className="text-xl font-semibold tracking-tight text-[#0F172A] sm:text-2xl">
            Alerts & Risk Evidence
          </h1>
          <p className="mt-0.5 text-xs text-[#64748B] sm:text-sm">
            Investigate duplicate payment and anomaly evidence, submit final review decisions, and
            export filtered CSV reports.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-3">
          {data ? (
            <p className="tabular-nums text-xs font-medium text-[#64748B]">
              <span className="font-semibold text-[#1E293B]">{data.total.toLocaleString('en-IN')}</span>{' '}
              matching alerts
            </p>
          ) : null}

          <button
            type="button"
            disabled={exporting}
            onClick={handleExportCsv}
            title="Exports all matching alerts across pages (up to 10,000 records)"
            className="inline-flex min-h-9 items-center gap-1.5 rounded-lg border border-[#E2E8F0] bg-white px-3.5 py-1.5 text-xs font-semibold text-[#0F172A] transition-colors duration-150 hover:border-teal-300 hover:bg-teal-50/60 hover:text-[#0D9488] disabled:cursor-not-allowed disabled:opacity-60"
          >
            <Download className="h-3.5 w-3.5" aria-hidden="true" />
            <span>{exporting ? 'Exporting CSV…' : 'Export CSV (All Matching)'}</span>
          </button>
        </div>
      </div>

      {exportError ? (
        <div role="alert" className="rounded-xl border border-rose-200 bg-rose-50 px-4 py-3 text-xs text-rose-900">
          {exportError}
        </div>
      ) : null}

      {exportSuccess ? (
        <div role="status" className="rounded-xl border border-emerald-200 bg-emerald-50 px-4 py-3 text-xs text-emerald-900">
          {exportSuccess}
        </div>
      ) : null}

      <section
        aria-label="Alert filters"
        className="rounded-xl border border-[#E2E8F0] bg-white p-4"
      >
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-12">
          <div className="lg:col-span-2">
            <label htmlFor="filter-alert-type" className="block text-[11px] font-semibold tracking-wide text-[#64748B] uppercase">
              Alert Type
            </label>
            <select
              id="filter-alert-type"
              value={alertType}
              onChange={(e) => {
                setAlertType(e.target.value);
                setOffset(0);
              }}
              className="mt-1 min-h-9 w-full rounded-lg border border-[#E2E8F0] bg-[#F8FAFC] px-2.5 text-sm text-[#1E293B] focus:bg-white"
            >
              <option value="">All types</option>
              <option value="exact_duplicate">Exact Duplicate</option>
              <option value="near_duplicate">Near Duplicate</option>
              <option value="rule_anomaly">Rule-Based Anomaly</option>
            </select>
          </div>

          <div className="lg:col-span-2">
            <label htmlFor="filter-severity" className="block text-[11px] font-semibold tracking-wide text-[#64748B] uppercase">
              Severity
            </label>
            <select
              id="filter-severity"
              value={severity}
              onChange={(e) => {
                setSeverity(e.target.value);
                setOffset(0);
              }}
              className="mt-1 min-h-9 w-full rounded-lg border border-[#E2E8F0] bg-[#F8FAFC] px-2.5 text-sm text-[#1E293B] focus:bg-white"
            >
              <option value="">All severities</option>
              <option value="low">Low</option>
              <option value="medium">Medium</option>
              <option value="high">High</option>
              <option value="critical">Critical</option>
            </select>
          </div>

          <div className="lg:col-span-2">
            <label htmlFor="filter-status" className="block text-[11px] font-semibold tracking-wide text-[#64748B] uppercase">
              Review Status
            </label>
            <select
              id="filter-status"
              value={status}
              onChange={(e) => {
                setStatus(e.target.value);
                setOffset(0);
              }}
              className="mt-1 min-h-9 w-full rounded-lg border border-[#E2E8F0] bg-[#F8FAFC] px-2.5 text-sm text-[#1E293B] focus:bg-white"
            >
              <option value="">All statuses</option>
              <option value="pending">Pending Review</option>
              <option value="confirmed">Confirmed</option>
              <option value="dismissed">Dismissed</option>
            </select>
          </div>

          <form onSubmit={handleSearchSubmit} className="sm:col-span-2 lg:col-span-6">
            <label htmlFor="filter-search" className="block text-[11px] font-semibold tracking-wide text-[#64748B] uppercase">
              Search Transaction Ref, Rule, or Reason
            </label>
            <div className="mt-1 flex items-center gap-2">
              <div className="relative flex-1">
                <Search
                  className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-[#64748B]"
                  aria-hidden="true"
                />
                <input
                  id="filter-search"
                  type="search"
                  maxLength={128}
                  value={searchInput}
                  onChange={(e) => setSearchInput(e.target.value)}
                  placeholder="e.g. TXN-DUP-001 or HIGH_PAYMENT_FREQUENCY"
                  className="min-h-9 w-full rounded-lg border border-[#E2E8F0] bg-[#F8FAFC] pr-3 pl-9 text-sm text-[#1E293B] placeholder:text-[#64748B] focus:bg-white"
                />
              </div>
              <button
                type="submit"
                className="inline-flex min-h-9 items-center rounded-lg bg-[#0F172A] px-3.5 py-1.5 text-xs font-semibold text-white transition-colors duration-150 hover:bg-slate-800"
              >
                Apply
              </button>
              {hasActiveFilters ? (
                <button
                  type="button"
                  onClick={resetFilters}
                  className="inline-flex min-h-9 items-center gap-1 rounded-lg border border-[#E2E8F0] bg-white px-2.5 py-1.5 text-xs font-medium text-[#1E293B] hover:bg-slate-50"
                >
                  <FilterX className="h-3.5 w-3.5" aria-hidden="true" />
                  <span>Reset</span>
                </button>
              ) : null}
            </div>
          </form>
        </div>
      </section>

      <section aria-labelledby="alerts-table-heading" className="space-y-3">
        <h2 id="alerts-table-heading" className="visually-hidden">
          Alerts list
        </h2>

        {loading ? (
          <LoadingState label="Loading alerts…" />
        ) : error ? (
          <ErrorState
            title="Unable to load alerts"
            message={error.message}
            code={error.code}
            onRetry={retry}
          />
        ) : data && data.alerts.length === 0 ? (
          <EmptyState
            title={hasActiveFilters ? 'No alerts match the selected filters' : 'No alerts found'}
            description={
              hasActiveFilters
                ? 'Try clearing or broadening your alert type, severity, status, or search filters.'
                : 'No persisted alerts exist yet. Run detection engines in the Detection Center.'
            }
            action={
              hasActiveFilters ? (
                <button
                  type="button"
                  onClick={resetFilters}
                  className="rounded-lg border border-[#E2E8F0] bg-white px-3 py-1.5 text-xs font-semibold text-[#1E293B] hover:bg-slate-50"
                >
                  Reset Filters
                </button>
              ) : undefined
            }
          />
        ) : data ? (
          <>
            <DataTable
              compact
              caption="Persisted duplicate and anomaly alerts"
              regionLabelId="alerts-table-heading"
              columns={columns}
              rows={data.alerts}
              getRowKey={(alert) => alert.id}
              selectedRowKey={selectedAlert?.id ?? null}
              onRowClick={(alert) => {
                setDetailError(null);
                setSelectedAlert(alert);
              }}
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

      <AlertDetailsDialog
        alert={selectedAlert}
        loading={detailLoading}
        errorMessage={detailError}
        onClose={handleCloseDetail}
        onAlertReviewed={handleAlertReviewed}
        onRefreshAlert={refreshAlertDetail}
      />
    </div>
  );
}
