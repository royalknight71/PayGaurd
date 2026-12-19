import { useState } from 'react';
import { Link } from 'react-router-dom';
import {
  Activity,
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  Fingerprint,
  GitCompare,
  Loader2,
  Play,
  SlidersHorizontal,
} from 'lucide-react';
import {
  getErrorMessage,
  PayGuardApiError,
  runAnomalyDetection,
  runExactDetection,
  runFuzzyDetection,
} from '../api/client';
import { ErrorState } from '../components/ui/ErrorState';
import type {
  AnomalyDetectionSummary,
  ExactDetectionSummary,
  FuzzyDetectionSummary,
} from '../types/api';

type EngineKey = 'exact' | 'fuzzy' | 'anomalies';

interface EngineError {
  message: string;
  code?: string;
}

function EngineStatusPill({
  running,
  hasError,
  hasSummary,
}: {
  running: boolean;
  hasError: boolean;
  hasSummary: boolean;
}) {
  if (running) {
    return (
      <span className="inline-flex items-center gap-1.5 rounded-full border border-teal-200 bg-teal-50 px-2.5 py-0.5 text-[11px] font-medium text-[#0D9488]">
        <Loader2 className="h-3 w-3 animate-spin" aria-hidden="true" />
        <span>Running</span>
      </span>
    );
  }
  if (hasError) {
    return (
      <span className="inline-flex items-center gap-1.5 rounded-full border border-rose-200 bg-rose-50 px-2.5 py-0.5 text-[11px] font-medium text-rose-800">
        <AlertTriangle className="h-3 w-3" aria-hidden="true" />
        <span>Attention Required</span>
      </span>
    );
  }
  if (hasSummary) {
    return (
      <span className="inline-flex items-center gap-1.5 rounded-full border border-emerald-200 bg-emerald-50 px-2.5 py-0.5 text-[11px] font-medium text-emerald-800">
        <CheckCircle2 className="h-3 w-3" aria-hidden="true" />
        <span>Completed</span>
      </span>
    );
  }
  return (
    <span className="inline-flex items-center rounded-full border border-[#E2E8F0] bg-[#F8FAFC] px-2.5 py-0.5 text-[11px] font-medium text-[#64748B]">
      Ready
    </span>
  );
}

function MetricTile({
  label,
  value,
  highlight = 'default',
}: {
  label: string;
  value: number;
  highlight?: 'default' | 'new' | 'existing';
}) {
  const boxClass =
    highlight === 'new'
      ? 'border-emerald-200 bg-emerald-50/70 text-emerald-950'
      : highlight === 'existing'
        ? 'border-[#E2E8F0] bg-slate-100/80 text-[#1E293B]'
        : 'border-[#E2E8F0] bg-[#F8FAFC] text-[#1E293B]';

  return (
    <div className={`rounded-lg border px-3.5 py-2.5 ${boxClass}`}>
      <dt className="text-[11px] font-medium text-[#64748B] uppercase">{label}</dt>
      <dd className="tabular-nums mt-1 text-lg font-semibold">{value.toLocaleString('en-IN')}</dd>
    </div>
  );
}

export function DetectionPage() {
  const [activeEngine, setActiveEngine] = useState<EngineKey | null>(null);

  const [exactSummary, setExactSummary] = useState<ExactDetectionSummary | null>(null);
  const [exactError, setExactError] = useState<EngineError | null>(null);

  const [fuzzySummary, setFuzzySummary] = useState<FuzzyDetectionSummary | null>(null);
  const [fuzzyError, setFuzzyError] = useState<EngineError | null>(null);

  const [anomalySummary, setAnomalySummary] = useState<AnomalyDetectionSummary | null>(null);
  const [anomalyError, setAnomalyError] = useState<EngineError | null>(null);

  const handleRunExact = async () => {
    if (activeEngine !== null) return;
    setActiveEngine('exact');
    setExactError(null);
    try {
      const summary = await runExactDetection();
      setExactSummary(summary);
    } catch (err) {
      setExactError({
        message: getErrorMessage(err, 'Exact duplicate detection failed.'),
        code: err instanceof PayGuardApiError ? err.code : undefined,
      });
    } finally {
      setActiveEngine(null);
    }
  };

  const handleRunFuzzy = async () => {
    if (activeEngine !== null) return;
    setActiveEngine('fuzzy');
    setFuzzyError(null);
    try {
      const summary = await runFuzzyDetection();
      setFuzzySummary(summary);
    } catch (err) {
      setFuzzyError({
        message: getErrorMessage(err, 'Fuzzy duplicate detection failed.'),
        code: err instanceof PayGuardApiError ? err.code : undefined,
      });
    } finally {
      setActiveEngine(null);
    }
  };

  const handleRunAnomalies = async () => {
    if (activeEngine !== null) return;
    setActiveEngine('anomalies');
    setAnomalyError(null);
    try {
      const summary = await runAnomalyDetection();
      setAnomalySummary(summary);
    } catch (err) {
      setAnomalyError({
        message: getErrorMessage(err, 'Rule-based anomaly detection failed.'),
        code: err instanceof PayGuardApiError ? err.code : undefined,
      });
    } finally {
      setActiveEngine(null);
    }
  };

  return (
    <div className="space-y-5">
      <div>
        <h1 id="main-content" tabIndex={-1} className="text-xl font-semibold tracking-tight text-[#0F172A] sm:text-2xl">
          Detection Center
        </h1>
        <p className="mt-0.5 text-xs text-[#64748B] sm:text-sm">
          Execute PayGuard&apos;s deterministic detection engines sequentially against persisted
          transactions. Repeated runs remain idempotent.
        </p>
      </div>

      <div className="space-y-4">
        {/* Exact Duplicate Detection */}
        <section
          aria-labelledby="exact-engine-heading"
          className="rounded-xl border border-[#E2E8F0] bg-white p-5 transition-colors duration-150"
        >
          <div className="flex flex-wrap items-start justify-between gap-4">
            <div className="flex max-w-3xl items-start gap-3.5">
              <span
                className="inline-flex h-10 w-10 shrink-0 items-center justify-center rounded-lg border border-teal-200 bg-teal-50 text-[#0D9488]"
                aria-hidden="true"
              >
                <Fingerprint className="h-5 w-5" />
              </span>
              <div className="space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <h2 id="exact-engine-heading" className="text-sm font-semibold text-[#1E293B]">
                    Exact Duplicate Detection
                  </h2>
                  <EngineStatusPill
                    running={activeEngine === 'exact'}
                    hasError={Boolean(exactError)}
                    hasSummary={Boolean(exactSummary)}
                  />
                </div>
                <p className="text-xs leading-relaxed text-[#64748B] sm:text-sm">
                  Identifies matching payment attributes across distinct transactions using
                  hash-based grouping on{' '}
                  <code className="rounded bg-[#F8FAFC] px-1.5 py-0.5 text-[11px] text-[#1E293B] ring-1 ring-[#E2E8F0]">
                    (vendor_id, normalized_invoice_reference, currency, amount_minor)
                  </code>
                  .
                </p>
              </div>
            </div>

            <button
              type="button"
              disabled={activeEngine !== null}
              onClick={() => void handleRunExact()}
              className="inline-flex min-h-9 shrink-0 items-center gap-2 rounded-lg bg-[#0F172A] px-4 py-2 text-xs font-semibold text-white transition-colors duration-150 hover:bg-slate-800 disabled:cursor-not-allowed disabled:opacity-50"
            >
              {activeEngine === 'exact' ? (
                <>
                  <Loader2 className="h-3.5 w-3.5 animate-spin text-teal-300" aria-hidden="true" />
                  <span>Running Exact Detection…</span>
                </>
              ) : (
                <>
                  <Play className="h-3.5 w-3.5 text-[#0D9488]" aria-hidden="true" />
                  <span>Run Detection</span>
                </>
              )}
            </button>
          </div>

          {exactError ? (
            <div className="mt-4">
              <ErrorState
                title="Exact duplicate detection error"
                message={exactError.message}
                code={exactError.code}
              />
            </div>
          ) : null}

          {exactSummary ? (
            <div className="mt-4 space-y-3 border-t border-[#E2E8F0] pt-4" aria-live="polite">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <p className="inline-flex items-center gap-1.5 text-xs font-semibold text-emerald-800">
                  <CheckCircle2 className="h-3.5 w-3.5 text-emerald-600" aria-hidden="true" />
                  <span>Execution status: {exactSummary.status}</span>
                </p>
                <Link
                  to="/alerts?alert_type=exact_duplicate"
                  className="inline-flex items-center gap-1 text-xs font-semibold text-[#0D9488] hover:text-teal-800"
                >
                  <span>Inspect exact duplicate alerts</span>
                  <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
                </Link>
              </div>

              <dl className="grid grid-cols-2 gap-3 sm:grid-cols-5">
                <MetricTile label="Transactions Scanned" value={exactSummary.transactions_scanned} />
                <MetricTile label="Duplicate Groups" value={exactSummary.duplicate_groups} />
                <MetricTile label="Candidate Pairs" value={exactSummary.candidate_pairs} />
                <MetricTile
                  label="New Alerts Created"
                  value={exactSummary.alerts_created}
                  highlight="new"
                />
                <MetricTile
                  label="Already Existing"
                  value={exactSummary.alerts_already_existing}
                  highlight="existing"
                />
              </dl>
            </div>
          ) : null}
        </section>

        {/* Fuzzy Duplicate Detection */}
        <section
          aria-labelledby="fuzzy-engine-heading"
          className="rounded-xl border border-[#E2E8F0] bg-white p-5 transition-colors duration-150"
        >
          <div className="flex flex-wrap items-start justify-between gap-4">
            <div className="flex max-w-3xl items-start gap-3.5">
              <span
                className="inline-flex h-10 w-10 shrink-0 items-center justify-center rounded-lg border border-blue-200 bg-blue-50 text-blue-700"
                aria-hidden="true"
              >
                <GitCompare className="h-5 w-5" />
              </span>
              <div className="space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <h2 id="fuzzy-engine-heading" className="text-sm font-semibold text-[#1E293B]">
                    Fuzzy Near-Duplicate Detection
                  </h2>
                  <EngineStatusPill
                    running={activeEngine === 'fuzzy'}
                    hasError={Boolean(fuzzyError)}
                    hasSummary={Boolean(fuzzySummary)}
                  />
                </div>
                <p className="text-xs leading-relaxed text-[#64748B] sm:text-sm">
                  Identifies similar normalized invoice references within matching vendor, currency,
                  and exact amount buckets using Unicode Levenshtein distance (edit distance 1–2,
                  ≥80% similarity, ≥5 characters, within 30 days).
                </p>
              </div>
            </div>

            <button
              type="button"
              disabled={activeEngine !== null}
              onClick={() => void handleRunFuzzy()}
              className="inline-flex min-h-9 shrink-0 items-center gap-2 rounded-lg bg-[#0F172A] px-4 py-2 text-xs font-semibold text-white transition-colors duration-150 hover:bg-slate-800 disabled:cursor-not-allowed disabled:opacity-50"
            >
              {activeEngine === 'fuzzy' ? (
                <>
                  <Loader2 className="h-3.5 w-3.5 animate-spin text-teal-300" aria-hidden="true" />
                  <span>Running Fuzzy Detection…</span>
                </>
              ) : (
                <>
                  <Play className="h-3.5 w-3.5 text-[#0D9488]" aria-hidden="true" />
                  <span>Run Detection</span>
                </>
              )}
            </button>
          </div>

          {fuzzyError ? (
            <div className="mt-4">
              <ErrorState
                title="Fuzzy duplicate detection error"
                message={fuzzyError.message}
                code={fuzzyError.code}
              />
            </div>
          ) : null}

          {fuzzySummary ? (
            <div className="mt-4 space-y-3 border-t border-[#E2E8F0] pt-4" aria-live="polite">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <p className="inline-flex items-center gap-1.5 text-xs font-semibold text-emerald-800">
                  <CheckCircle2 className="h-3.5 w-3.5 text-emerald-600" aria-hidden="true" />
                  <span>Execution status: {fuzzySummary.status}</span>
                </p>
                <Link
                  to="/alerts?alert_type=near_duplicate"
                  className="inline-flex items-center gap-1 text-xs font-semibold text-[#0D9488] hover:text-teal-800"
                >
                  <span>Inspect near-duplicate alerts</span>
                  <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
                </Link>
              </div>

              <dl className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                <MetricTile label="Transactions Scanned" value={fuzzySummary.transactions_scanned} />
                <MetricTile label="Candidate Groups" value={fuzzySummary.candidate_groups} />
                <MetricTile label="Pairs Examined" value={fuzzySummary.candidate_pairs_examined} />
                <MetricTile label="Exact Matches Skipped" value={fuzzySummary.exact_matches_skipped} />
                <MetricTile label="Similarity Comparisons" value={fuzzySummary.similarity_comparisons} />
                <MetricTile label="Near-Duplicate Pairs" value={fuzzySummary.near_duplicate_pairs} />
                <MetricTile
                  label="New Alerts Created"
                  value={fuzzySummary.alerts_created}
                  highlight="new"
                />
                <MetricTile
                  label="Already Existing"
                  value={fuzzySummary.alerts_already_existing}
                  highlight="existing"
                />
              </dl>
            </div>
          ) : null}
        </section>

        {/* Anomaly Detection */}
        <section
          aria-labelledby="anomaly-engine-heading"
          className="rounded-xl border border-[#E2E8F0] bg-white p-5 transition-colors duration-150"
        >
          <div className="flex flex-wrap items-start justify-between gap-4">
            <div className="flex max-w-3xl items-start gap-3.5">
              <span
                className="inline-flex h-10 w-10 shrink-0 items-center justify-center rounded-lg border border-sky-200 bg-sky-50 text-sky-700"
                aria-hidden="true"
              >
                <SlidersHorizontal className="h-5 w-5" />
              </span>
              <div className="space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <h2 id="anomaly-engine-heading" className="text-sm font-semibold text-[#1E293B]">
                    Rule-Based Anomaly Detection
                  </h2>
                  <EngineStatusPill
                    running={activeEngine === 'anomalies'}
                    hasError={Boolean(anomalyError)}
                    hasSummary={Boolean(anomalySummary)}
                  />
                </div>
                <p className="text-xs leading-relaxed text-[#64748B] sm:text-sm">
                  Evaluates causal vendor payment histories across two deterministic rules:
                </p>
                <ul className="list-disc space-y-0.5 pl-4 text-xs text-[#64748B]">
                  <li>
                    <strong className="text-[#1E293B]">High Payment Frequency</strong> (
                    <code>HIGH_PAYMENT_FREQUENCY</code>): flags the 3rd+ payment to the same vendor
                    within a rolling 24-hour window.
                  </li>
                  <li>
                    <strong className="text-[#1E293B]">Unusual Payment Amount</strong> (
                    <code>UNUSUAL_PAYMENT_AMOUNT</code>): flags payments ≥ INR 10,000 that are ≥
                    3× the vendor&apos;s 90-day historical lower median (5–20 prior payments).
                  </li>
                </ul>
              </div>
            </div>

            <button
              type="button"
              disabled={activeEngine !== null}
              onClick={() => void handleRunAnomalies()}
              className="inline-flex min-h-9 shrink-0 items-center gap-2 rounded-lg bg-[#0F172A] px-4 py-2 text-xs font-semibold text-white transition-colors duration-150 hover:bg-slate-800 disabled:cursor-not-allowed disabled:opacity-50"
            >
              {activeEngine === 'anomalies' ? (
                <>
                  <Loader2 className="h-3.5 w-3.5 animate-spin text-teal-300" aria-hidden="true" />
                  <span>Running Anomaly Rules…</span>
                </>
              ) : (
                <>
                  <Activity className="h-3.5 w-3.5 text-[#0D9488]" aria-hidden="true" />
                  <span>Run Detection</span>
                </>
              )}
            </button>
          </div>

          {anomalyError ? (
            <div className="mt-4">
              <ErrorState
                title="Anomaly detection error"
                message={anomalyError.message}
                code={anomalyError.code}
              />
            </div>
          ) : null}

          {anomalySummary ? (
            <div className="mt-4 space-y-3 border-t border-[#E2E8F0] pt-4" aria-live="polite">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <p className="inline-flex items-center gap-1.5 text-xs font-semibold text-emerald-800">
                  <CheckCircle2 className="h-3.5 w-3.5 text-emerald-600" aria-hidden="true" />
                  <span>Execution status: {anomalySummary.status}</span>
                </p>
                <Link
                  to="/alerts?alert_type=rule_anomaly"
                  className="inline-flex items-center gap-1 text-xs font-semibold text-[#0D9488] hover:text-teal-800"
                >
                  <span>Inspect rule anomaly alerts</span>
                  <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
                </Link>
              </div>

              <dl className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                <MetricTile label="Transactions Scanned" value={anomalySummary.transactions_scanned} />
                <MetricTile label="Vendor Groups" value={anomalySummary.vendor_groups} />
                <MetricTile label="Rules Evaluated" value={anomalySummary.rules_evaluated} />
                <MetricTile
                  label="Frequency Candidates"
                  value={anomalySummary.high_payment_frequency_candidates}
                />
                <MetricTile
                  label="Unusual Amount Candidates"
                  value={anomalySummary.unusual_payment_amount_candidates}
                />
                <MetricTile label="Total Candidates" value={anomalySummary.anomaly_candidates} />
                <MetricTile
                  label="New Alerts Created"
                  value={anomalySummary.alerts_created}
                  highlight="new"
                />
                <MetricTile
                  label="Already Existing"
                  value={anomalySummary.alerts_already_existing}
                  highlight="existing"
                />
              </dl>
            </div>
          ) : null}
        </section>
      </div>
    </div>
  );
}
