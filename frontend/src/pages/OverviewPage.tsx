import { useCallback, useEffect, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import {
  Activity,
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  Clock,
  Database,
  FileSpreadsheet,
  ShieldAlert,
  Upload,
  XCircle,
} from 'lucide-react';
import {
  Bar,
  BarChart,
  CartesianGrid,
  Cell,
  LabelList,
  Pie,
  PieChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts';
import {
  getDashboardSummary,
  getErrorMessage,
  isAbortError,
  listAlerts,
  listIngestionBatches,
  PayGuardApiError,
} from '../api/client';
import { DataTable, type DataTableColumn } from '../components/ui/DataTable';
import { EmptyState } from '../components/ui/EmptyState';
import { ErrorState } from '../components/ui/ErrorState';
import { LoadingState } from '../components/ui/LoadingState';
import { SeverityBadge } from '../components/ui/SeverityBadge';
import { StatCard } from '../components/ui/StatCard';
import { StatusBadge } from '../components/ui/StatusBadge';
import type { Alert, DashboardSummary, IngestionBatch } from '../types/api';
import { formatAlertType, formatTimestamp } from '../utils/formatters';

interface OverviewState {
  summary: DashboardSummary;
  recentAlerts: Alert[];
  recentBatches: IngestionBatch[];
}

interface ChartDatum {
  key: string;
  label: string;
  count: number;
  color: string;
}

function ChartTooltip({
  active,
  payload,
  totalAlerts,
}: {
  active?: boolean;
  payload?: Array<{ payload: ChartDatum }>;
  totalAlerts: number;
}) {
  if (!active || !payload || payload.length === 0) {
    return null;
  }
  const item = payload[0]?.payload;
  if (!item) {
    return null;
  }
  const pct = totalAlerts > 0 ? Math.round((item.count / totalAlerts) * 100) : 0;

  return (
    <div className="rounded-lg border border-[#E2E8F0] bg-white px-3 py-2 text-xs shadow-sm">
      <div className="flex items-center gap-2 font-semibold text-[#1E293B]">
        <span
          className="h-2 w-2 rounded-full"
          style={{ backgroundColor: item.color }}
          aria-hidden="true"
        />
        <span>{item.label}</span>
      </div>
      <p className="tabular-nums mt-1 text-[#64748B]">
        <span className="font-semibold text-[#1E293B]">{item.count.toLocaleString('en-IN')}</span>{' '}
        alerts ({pct}%)
      </p>
    </div>
  );
}

export function OverviewPage() {
  const navigate = useNavigate();
  const [data, setData] = useState<OverviewState | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<{ message: string; code?: string } | null>(null);
  const [reloadToken, setReloadToken] = useState(0);

  const retry = useCallback(() => {
    setReloadToken((t) => t + 1);
  }, []);

  useEffect(() => {
    let active = true;
    const controller = new AbortController();

    async function loadOverview() {
      setLoading(true);
      setError(null);
      try {
        const [summary, alertsRes, batchesRes] = await Promise.all([
          getDashboardSummary(controller.signal),
          listAlerts({ limit: 5, offset: 0 }, controller.signal),
          listIngestionBatches({ limit: 5, offset: 0 }, controller.signal),
        ]);

        if (!active) {
          return;
        }
        setData({
          summary,
          recentAlerts: alertsRes.alerts,
          recentBatches: batchesRes.batches,
        });
      } catch (err) {
        if (!active || isAbortError(err)) {
          return;
        }
        setData(null);
        setError({
          message: getErrorMessage(err, 'Failed to load Overview dashboard metrics.'),
          code: err instanceof PayGuardApiError ? err.code : undefined,
        });
      } finally {
        if (active) {
          setLoading(false);
        }
      }
    }

    void loadOverview();

    return () => {
      active = false;
      controller.abort();
    };
  }, [reloadToken]);

  const totalAlerts = data?.summary.total_alerts ?? 0;

  const alertTypeData: ChartDatum[] = data
    ? [
        {
          key: 'exact_duplicate',
          label: formatAlertType('exact_duplicate'),
          count: data.summary.alerts_by_type.exact_duplicate,
          color: '#0D9488',
        },
        {
          key: 'near_duplicate',
          label: formatAlertType('near_duplicate'),
          count: data.summary.alerts_by_type.near_duplicate,
          color: '#2563EB',
        },
        {
          key: 'rule_anomaly',
          label: formatAlertType('rule_anomaly'),
          count: data.summary.alerts_by_type.rule_anomaly,
          color: '#0284C7',
        },
      ]
    : [];

  const severityData: ChartDatum[] = data
    ? [
        { key: 'low', label: 'Low', count: data.summary.alerts_by_severity.low, color: '#0284C7' },
        {
          key: 'medium',
          label: 'Medium',
          count: data.summary.alerts_by_severity.medium,
          color: '#D97706',
        },
        { key: 'high', label: 'High', count: data.summary.alerts_by_severity.high, color: '#EA580C' },
        {
          key: 'critical',
          label: 'Critical',
          count: data.summary.alerts_by_severity.critical,
          color: '#E11D48',
        },
      ]
    : [];

  const nonZeroSeverityData = severityData.filter((item) => item.count > 0);

  const recentAlertColumns: DataTableColumn<Alert>[] = [
    {
      key: 'id',
      header: 'Alert',
      render: (alert) => (
        <span className="tabular-nums font-semibold text-[#1E293B]">#{alert.id}</span>
      ),
    },
    {
      key: 'alert_type',
      header: 'Type',
      render: (alert) => (
        <span className="font-medium text-[#1E293B]">{formatAlertType(alert.alert_type)}</span>
      ),
    },
    {
      key: 'external_transaction_id',
      header: 'Transaction Ref',
      render: (alert) => (
        <span className="font-mono text-xs text-[#1E293B]">{alert.external_transaction_id}</span>
      ),
    },
    {
      key: 'risk_score',
      header: 'Score',
      align: 'right',
      render: (alert) => (
        <span className="tabular-nums font-semibold text-[#1E293B]">{alert.risk_score}</span>
      ),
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
      key: 'created_at',
      header: 'Created',
      render: (alert) => (
        <span className="tabular-nums text-xs text-[#64748B] whitespace-nowrap">
          {formatTimestamp(alert.created_at)}
        </span>
      ),
    },
  ];

  const recentBatchColumns: DataTableColumn<IngestionBatch>[] = [
    {
      key: 'filename',
      header: 'Filename',
      render: (batch) => (
        <span className="font-medium text-[#1E293B]" title={batch.original_filename}>
          {batch.original_filename}
        </span>
      ),
    },
    {
      key: 'status',
      header: 'Status',
      render: (batch) => <StatusBadge status={batch.status} kind="batch" />,
    },
    {
      key: 'total_rows',
      header: 'Total',
      align: 'right',
      render: (batch) => <span className="tabular-nums">{batch.total_rows.toLocaleString('en-IN')}</span>,
    },
    {
      key: 'accepted_rows',
      header: 'Accepted',
      align: 'right',
      render: (batch) => (
        <span className="tabular-nums font-medium text-emerald-700">
          {batch.accepted_rows.toLocaleString('en-IN')}
        </span>
      ),
    },
    {
      key: 'rejected_rows',
      header: 'Rejected',
      align: 'right',
      render: (batch) => (
        <span className="tabular-nums font-medium text-amber-700">
          {batch.rejected_rows.toLocaleString('en-IN')}
        </span>
      ),
    },
    {
      key: 'created_at',
      header: 'Ingested At',
      render: (batch) => (
        <span className="tabular-nums text-xs text-[#64748B] whitespace-nowrap">
          {formatTimestamp(batch.created_at)}
        </span>
      ),
    },
  ];

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 id="main-content" tabIndex={-1} className="text-xl font-semibold tracking-tight text-[#0F172A] sm:text-2xl">
            Risk Monitoring Overview
          </h1>
          <p className="mt-0.5 text-xs text-[#64748B] sm:text-sm">
            Persisted transaction volume, batch ingestion, and alert breakdown requiring manual review.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Link
            to="/detection"
            className="inline-flex min-h-9 items-center gap-1.5 rounded-lg bg-[#0F172A] px-3.5 py-1.5 text-xs font-semibold text-white transition-colors duration-150 hover:bg-slate-800"
          >
            <Activity className="h-3.5 w-3.5 text-[#0D9488]" aria-hidden="true" />
            <span>Run Detection</span>
          </Link>
          <Link
            to="/transactions"
            className="inline-flex min-h-9 items-center gap-1.5 rounded-lg border border-[#E2E8F0] bg-white px-3 py-1.5 text-xs font-medium text-[#1E293B] transition-colors duration-150 hover:bg-slate-50"
          >
            <Upload className="h-3.5 w-3.5 text-[#64748B]" aria-hidden="true" />
            <span>Upload Transactions</span>
          </Link>
          <Link
            to="/alerts"
            className="inline-flex min-h-9 items-center gap-1.5 rounded-lg border border-teal-200 bg-teal-50/70 px-3 py-1.5 text-xs font-semibold text-[#0D9488] transition-colors duration-150 hover:bg-teal-100/70"
          >
            <AlertTriangle className="h-3.5 w-3.5" aria-hidden="true" />
            <span>Inspect Alerts</span>
          </Link>
        </div>
      </div>

      {loading ? (
        <LoadingState label="Loading Overview statistics from PayGuard…" />
      ) : error ? (
        <ErrorState
          title="Unable to load dashboard summary"
          message={error.message}
          code={error.code}
          onRetry={retry}
        />
      ) : data ? (
        <>
          <section
            aria-label="Key monitoring metrics"
            className="grid grid-cols-1 gap-3.5 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-5"
          >
            <StatCard
              label="Total Transactions"
              value={data.summary.total_transactions}
              subtitle="Persisted INR records"
              icon={<Database className="h-4 w-4" />}
              accent="blue"
            />
            <StatCard
              label="Ingestion Batches"
              value={data.summary.total_ingestion_batches}
              subtitle="Committed CSV uploads"
              icon={<FileSpreadsheet className="h-4 w-4" />}
              accent="teal"
            />
            <StatCard
              label="Total Alerts"
              value={data.summary.total_alerts}
              subtitle="Generated findings"
              icon={<AlertTriangle className="h-4 w-4" />}
              accent="slate"
              emphasized
            />
            <StatCard
              label="Pending Alerts"
              value={data.summary.pending_alerts}
              subtitle="Awaiting manual review"
              icon={<Clock className="h-4 w-4" />}
              accent="amber"
              emphasized
            />
            <StatCard
              label="High & Critical"
              value={data.summary.high_and_critical_alerts}
              subtitle="Priority risk tier"
              icon={<ShieldAlert className="h-4 w-4" />}
              accent="red"
              emphasized
            />
          </section>

          <section
            aria-label="Alert review progress"
            className="rounded-xl border border-[#E2E8F0] bg-white p-4 sm:p-5"
          >
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <div>
                <h2 className="text-sm font-semibold text-[#1E293B]">Review Queue Status</h2>
                <p className="text-xs text-[#64748B]">
                  Database-backed review counts. Dismissed alerts do not represent confirmed fraud or
                  recovered funds.
                </p>
              </div>
              <Link
                to="/audit-logs"
                className="inline-flex items-center gap-1 text-xs font-semibold text-[#0D9488] hover:text-teal-800"
              >
                <span>View audit trail</span>
                <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
              </Link>
            </div>

            <div className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-3">
              <div className="flex items-center justify-between rounded-lg border border-[#E2E8F0] bg-[#F8FAFC] px-3.5 py-2.5">
                <div className="flex items-center gap-2">
                  <Clock className="h-4 w-4 text-amber-600" aria-hidden="true" />
                  <div>
                    <p className="text-xs font-medium text-[#1E293B]">Pending Review</p>
                    <p className="text-[11px] text-[#64748B]">Awaiting analyst decision</p>
                  </div>
                </div>
                <span className="tabular-nums text-lg font-semibold text-[#0F172A]">
                  {data.summary.pending_alerts.toLocaleString('en-IN')}
                </span>
              </div>

              <div className="flex items-center justify-between rounded-lg border border-emerald-200 bg-emerald-50/50 px-3.5 py-2.5">
                <div className="flex items-center gap-2">
                  <CheckCircle2 className="h-4 w-4 text-emerald-700" aria-hidden="true" />
                  <div>
                    <p className="text-xs font-medium text-[#1E293B]">Confirmed Findings</p>
                    <p className="text-[11px] text-[#64748B]">Accepted after review</p>
                  </div>
                </div>
                <span className="tabular-nums text-lg font-semibold text-emerald-800">
                  {data.summary.confirmed_alerts.toLocaleString('en-IN')}
                </span>
              </div>

              <div className="flex items-center justify-between rounded-lg border border-rose-200 bg-rose-50/50 px-3.5 py-2.5">
                <div className="flex items-center gap-2">
                  <XCircle className="h-4 w-4 text-rose-700" aria-hidden="true" />
                  <div>
                    <p className="text-xs font-medium text-[#1E293B]">Dismissed Alerts</p>
                    <p className="text-[11px] text-[#64748B]">Cleared after investigation</p>
                  </div>
                </div>
                <span className="tabular-nums text-lg font-semibold text-rose-800">
                  {data.summary.dismissed_alerts.toLocaleString('en-IN')}
                </span>
              </div>
            </div>
          </section>

          <section aria-label="Alert distributions" className="grid grid-cols-1 gap-4 lg:grid-cols-2">
            <div className="rounded-xl border border-[#E2E8F0] bg-white p-4 sm:p-5">
              <div className="flex items-baseline justify-between gap-2">
                <div>
                  <h2 className="text-sm font-semibold text-[#1E293B]">Alert Type Distribution</h2>
                  <p className="text-xs text-[#64748B]">Persisted alerts by detection engine</p>
                </div>
                <span className="tabular-nums text-xs font-medium text-[#64748B]">
                  {totalAlerts.toLocaleString('en-IN')} total
                </span>
              </div>

              {totalAlerts === 0 ? (
                <div className="mt-3">
                  <EmptyState
                    title="No alerts generated yet"
                    description="Upload transactions and run detection engines to populate alert counts."
                  />
                </div>
              ) : (
                <>
                  <div
                    className="mt-3 h-40 w-full"
                    role="img"
                    aria-label={`Alert type counts: Exact Duplicate ${data.summary.alerts_by_type.exact_duplicate}, Near Duplicate ${data.summary.alerts_by_type.near_duplicate}, Rule-Based Anomaly ${data.summary.alerts_by_type.rule_anomaly}`}
                  >
                    <ResponsiveContainer width="100%" height={160}>
                      <BarChart
                        layout="vertical"
                        data={alertTypeData}
                        margin={{ top: 4, right: 32, left: 4, bottom: 4 }}
                      >
                        <CartesianGrid strokeDasharray="3 3" stroke="#E2E8F0" horizontal={false} />
                        <XAxis
                          type="number"
                          allowDecimals={false}
                          tick={{ fontSize: 11, fill: '#64748B' }}
                          axisLine={{ stroke: '#E2E8F0' }}
                          tickLine={false}
                        />
                        <YAxis
                          type="category"
                          dataKey="label"
                          width={132}
                          tick={{ fontSize: 12, fill: '#1E293B', fontWeight: 500 }}
                          axisLine={false}
                          tickLine={false}
                        />
                        <Tooltip
                          cursor={{ fill: '#F8FAFC' }}
                          content={<ChartTooltip totalAlerts={totalAlerts} />}
                        />
                        <Bar dataKey="count" barSize={20} radius={[0, 5, 5, 0]}>
                          {alertTypeData.map((entry) => (
                            <Cell key={entry.key} fill={entry.color} />
                          ))}
                          <LabelList
                            dataKey="count"
                            position="right"
                            style={{ fontSize: 11, fontWeight: 600, fill: '#1E293B' }}
                          />
                        </Bar>
                      </BarChart>
                    </ResponsiveContainer>
                  </div>

                  <ul className="mt-3 grid grid-cols-1 gap-2 border-t border-[#E2E8F0] pt-3 sm:grid-cols-3">
                    {alertTypeData.map((item) => (
                      <li
                        key={item.key}
                        className="flex items-center justify-between rounded-lg bg-[#F8FAFC] px-2.5 py-1.5 text-xs"
                      >
                        <span className="flex items-center gap-1.5 font-medium text-[#1E293B]">
                          <span
                            className="h-2 w-2 shrink-0 rounded-full"
                            style={{ backgroundColor: item.color }}
                            aria-hidden="true"
                          />
                          <span className="truncate">{item.label}</span>
                        </span>
                        <span className="tabular-nums font-semibold text-[#1E293B]">
                          {item.count.toLocaleString('en-IN')}
                        </span>
                      </li>
                    ))}
                  </ul>
                </>
              )}
            </div>

            <div className="rounded-xl border border-[#E2E8F0] bg-white p-4 sm:p-5">
              <div className="flex items-baseline justify-between gap-2">
                <div>
                  <h2 className="text-sm font-semibold text-[#1E293B]">Risk Severity Distribution</h2>
                  <p className="text-xs text-[#64748B]">Persisted alerts across severity tiers</p>
                </div>
                <span className="tabular-nums text-xs font-medium text-[#64748B]">
                  {data.summary.high_and_critical_alerts.toLocaleString('en-IN')} high/critical
                </span>
              </div>

              {totalAlerts === 0 ? (
                <div className="mt-3">
                  <EmptyState
                    title="No severity metrics yet"
                    description="Run detection to classify alerts across Low, Medium, High, and Critical tiers."
                  />
                </div>
              ) : (
                <>
                  <div
                    className="relative mt-3 h-40 w-full"
                    role="img"
                    aria-label={`Severity counts: Low ${data.summary.alerts_by_severity.low}, Medium ${data.summary.alerts_by_severity.medium}, High ${data.summary.alerts_by_severity.high}, Critical ${data.summary.alerts_by_severity.critical}`}
                  >
                    <ResponsiveContainer width="100%" height={160}>
                      <PieChart>
                        <Pie
                          data={nonZeroSeverityData}
                          dataKey="count"
                          nameKey="label"
                          cx="50%"
                          cy="50%"
                          innerRadius={46}
                          outerRadius={70}
                          paddingAngle={2}
                          stroke="#FFFFFF"
                          strokeWidth={2}
                        >
                          {nonZeroSeverityData.map((entry) => (
                            <Cell key={entry.key} fill={entry.color} />
                          ))}
                        </Pie>
                        <Tooltip content={<ChartTooltip totalAlerts={totalAlerts} />} />
                      </PieChart>
                    </ResponsiveContainer>
                    <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center">
                      <span className="tabular-nums text-xl font-semibold text-[#0F172A]">
                        {totalAlerts.toLocaleString('en-IN')}
                      </span>
                      <span className="text-[11px] font-medium text-[#64748B]">Alerts</span>
                    </div>
                  </div>

                  <ul className="mt-3 grid grid-cols-2 gap-2 border-t border-[#E2E8F0] pt-3 sm:grid-cols-4">
                    {severityData.map((item) => (
                      <li
                        key={item.key}
                        className="flex items-center justify-between rounded-lg bg-[#F8FAFC] px-2.5 py-1.5 text-xs"
                      >
                        <span className="flex items-center gap-1.5 font-medium text-[#1E293B]">
                          <span
                            className="h-2 w-2 shrink-0 rounded-full"
                            style={{ backgroundColor: item.color }}
                            aria-hidden="true"
                          />
                          <span>{item.label}</span>
                        </span>
                        <span className="tabular-nums font-semibold text-[#1E293B]">
                          {item.count.toLocaleString('en-IN')}
                        </span>
                      </li>
                    ))}
                  </ul>
                </>
              )}
            </div>
          </section>

          <section aria-labelledby="recent-alerts-heading" className="space-y-2.5">
            <div className="flex items-center justify-between gap-2">
              <div>
                <h2 id="recent-alerts-heading" className="text-sm font-semibold text-[#1E293B]">
                  Recent Alerts
                </h2>
                <p className="text-xs text-[#64748B]">
                  Latest findings awaiting review. Click any row to inspect evidence.
                </p>
              </div>
              <Link
                to="/alerts"
                className="inline-flex items-center gap-1 text-xs font-semibold text-[#0D9488] hover:text-teal-800"
              >
                <span>View all alerts</span>
                <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
              </Link>
            </div>

            {data.recentAlerts.length === 0 ? (
              <EmptyState
                title="No persisted alerts"
                description="Once detection finds duplicate or anomalous payments, the most recent alerts will appear here."
              />
            ) : (
              <DataTable
                compact
                caption="Recent persisted alerts"
                regionLabelId="recent-alerts-heading"
                columns={recentAlertColumns}
                rows={data.recentAlerts}
                getRowKey={(alert) => alert.id}
                onRowClick={(alert) => navigate(`/alerts?alertId=${alert.id}`)}
              />
            )}
          </section>

          <section aria-labelledby="recent-batches-heading" className="space-y-2.5">
            <div className="flex items-center justify-between gap-2">
              <div>
                <h2 id="recent-batches-heading" className="text-sm font-semibold text-[#1E293B]">
                  Recent Ingestion Batches
                </h2>
                <p className="text-xs text-[#64748B]">Most recent CSV imports recorded in PostgreSQL</p>
              </div>
              <Link
                to="/transactions"
                className="inline-flex items-center gap-1 text-xs font-semibold text-[#0D9488] hover:text-teal-800"
              >
                <span>Browse transactions</span>
                <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
              </Link>
            </div>

            {data.recentBatches.length === 0 ? (
              <EmptyState
                title="No ingestion batches yet"
                description="Upload a CSV file on the Transactions page to import payment records."
              />
            ) : (
              <DataTable
                compact
                caption="Recent CSV ingestion batches"
                regionLabelId="recent-batches-heading"
                columns={recentBatchColumns}
                rows={data.recentBatches}
                getRowKey={(batch) => batch.batch_id}
              />
            )}
          </section>
        </>
      ) : null}
    </div>
  );
}
