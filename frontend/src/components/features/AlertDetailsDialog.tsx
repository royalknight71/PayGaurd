import { useCallback, useEffect, useRef, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  History,
  Info,
  ShieldCheck,
  X,
  XCircle,
} from 'lucide-react';
import {
  getErrorMessage,
  isAbortError,
  listAuditLogs,
  PayGuardApiError,
  reviewAlert,
} from '../../api/client';
import type {
  Alert,
  AlertReviewDecision,
  AlertReviewResult,
  AuditLogEntry,
  DetectionDetails,
} from '../../types/api';
import {
  formatAlertStatus,
  formatAlertType,
  formatDurationSeconds,
  formatMinorAmount,
  formatRuleCode,
  formatTimestamp,
} from '../../utils/formatters';
import { SeverityBadge } from '../ui/SeverityBadge';
import { StatusBadge } from '../ui/StatusBadge';

const MAX_REVIEW_NOTE_CHARS = 500;

export interface AlertDetailsDialogProps {
  alert: Alert | null;
  loading?: boolean;
  errorMessage?: string | null;
  onClose: () => void;
  onAlertReviewed?: (alertId: number, result: AlertReviewResult) => void;
  onRefreshAlert?: (alertId: number) => Promise<void> | void;
}

function countUnicodeRunes(value: string): number {
  return Array.from(value).length;
}

function EvidenceRow({ label, value, mono = false }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="flex flex-col gap-0.5 rounded-lg border border-[#E2E8F0] bg-[#F8FAFC] px-3 py-2">
      <dt className="text-[11px] font-medium text-[#64748B] uppercase">{label}</dt>
      <dd className={`text-sm font-medium text-[#1E293B] ${mono ? 'font-mono text-xs' : ''}`}>
        {value}
      </dd>
    </div>
  );
}

function StructuredEvidence({ alert }: { alert: Alert }) {
  const details: DetectionDetails = alert.detection_details ?? {};
  const currency = typeof details.currency === 'string' ? details.currency : 'INR';

  if (alert.alert_type === 'exact_duplicate') {
    const matchedFields = Array.isArray(details.matched_fields)
      ? details.matched_fields.join(', ')
      : '—';
    return (
      <dl className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
        <EvidenceRow label="Vendor ID" value={String(details.vendor_id ?? '—')} mono />
        <EvidenceRow
          label="Normalized Invoice"
          value={String(details.normalized_invoice_reference ?? '—')}
          mono
        />
        <EvidenceRow
          label="Amount"
          value={formatMinorAmount(details.amount_minor, currency)}
        />
        <EvidenceRow
          label="Time Difference"
          value={formatDurationSeconds(details.time_difference_seconds)}
        />
        <EvidenceRow label="Algorithm" value={String(details.algorithm ?? '—')} mono />
        <EvidenceRow label="Matched Fields" value={matchedFields} mono />
      </dl>
    );
  }

  if (alert.alert_type === 'near_duplicate') {
    const similarity =
      typeof details.similarity_percent === 'number'
        ? `${details.similarity_percent.toFixed(2)}% (min ${details.similarity_threshold_percent ?? 80}%)`
        : '—';

    return (
      <dl className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
        <EvidenceRow label="Vendor ID" value={String(details.vendor_id ?? '—')} mono />
        <EvidenceRow
          label="Amount"
          value={formatMinorAmount(details.amount_minor, currency)}
        />
        <EvidenceRow
          label="Normalized Invoice A"
          value={String(details.normalized_invoice_reference_a ?? '—')}
          mono
        />
        <EvidenceRow
          label="Normalized Invoice B"
          value={String(details.normalized_invoice_reference_b ?? '—')}
          mono
        />
        <EvidenceRow
          label="Levenshtein Edit Distance"
          value={
            typeof details.edit_distance === 'number'
              ? `${details.edit_distance} (max ${details.max_edit_distance ?? 2})`
              : '—'
          }
        />
        <EvidenceRow label="Normalized Similarity" value={similarity} />
        <EvidenceRow
          label="Time Difference"
          value={`${formatDurationSeconds(details.time_difference_seconds)} (window ${details.max_time_window_days ?? 30}d)`}
        />
        <EvidenceRow label="Algorithm" value={String(details.algorithm ?? '—')} mono />
      </dl>
    );
  }

  if (alert.alert_type === 'rule_anomaly') {
    const ruleCode = alert.rule_code ?? details.rule_code;
    if (ruleCode === 'HIGH_PAYMENT_FREQUENCY') {
      return (
        <dl className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          <EvidenceRow label="Rule Code" value={formatRuleCode(ruleCode)} />
          <EvidenceRow label="Vendor ID" value={String(details.vendor_id ?? '—')} mono />
          <EvidenceRow
            label="Payments in Window"
            value={
              typeof details.payment_count === 'number'
                ? `${details.payment_count} (threshold ≥ ${details.minimum_payment_count ?? 3})`
                : '—'
            }
          />
          <EvidenceRow
            label="Rolling Window"
            value={
              typeof details.window_hours === 'number' ? `${details.window_hours} hours` : '24 hours'
            }
          />
          <EvidenceRow label="Window Start" value={formatTimestamp(details.window_start)} />
          <EvidenceRow label="Window End" value={formatTimestamp(details.window_end)} />
          <EvidenceRow
            label="Earliest Qualifying Payment"
            value={formatTimestamp(details.earliest_qualifying_timestamp)}
          />
          <EvidenceRow label="Algorithm" value={String(details.algorithm ?? '—')} mono />
        </dl>
      );
    }

    if (ruleCode === 'UNUSUAL_PAYMENT_AMOUNT') {
      return (
        <dl className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          <EvidenceRow label="Rule Code" value={formatRuleCode(ruleCode)} />
          <EvidenceRow label="Vendor ID" value={String(details.vendor_id ?? '—')} mono />
          <EvidenceRow
            label="Current Payment Amount"
            value={formatMinorAmount(details.current_amount_minor, currency)}
          />
          <EvidenceRow
            label="Historical Median Baseline"
            value={formatMinorAmount(details.historical_median_minor, currency)}
          />
          <EvidenceRow
            label="Observed Ratio"
            value={
              typeof details.display_amount_ratio === 'number'
                ? `${details.display_amount_ratio.toFixed(2)}× (integer quotient ${details.amount_multiplier ?? '—'}×, min ${details.minimum_amount_multiplier ?? 3}×)`
                : '—'
            }
          />
          <EvidenceRow
            label="Historical Observations"
            value={
              typeof details.historical_payment_count === 'number'
                ? `${details.historical_payment_count} payments (${details.lookback_days ?? 90}d lookback, min ${details.minimum_historical_payments ?? 5})`
                : '—'
            }
          />
          <EvidenceRow label="Median Policy" value={String(details.median_policy ?? 'lower_median')} mono />
          <EvidenceRow label="Algorithm" value={String(details.algorithm ?? '—')} mono />
        </dl>
      );
    }
  }

  return (
    <p className="text-sm text-[#64748B]">
      No structured fields were recognized for this alert. Expand the raw detection payload below to
      inspect stored JSONB metadata.
    </p>
  );
}

export function AlertDetailsDialog({
  alert,
  loading = false,
  errorMessage = null,
  onClose,
  onAlertReviewed,
  onRefreshAlert,
}: AlertDetailsDialogProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const [showRawJson, setShowRawJson] = useState(false);

  const [reviewNote, setReviewNote] = useState('');
  const [pendingDecision, setPendingDecision] = useState<AlertReviewDecision | null>(null);
  const [validationError, setValidationError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<{ message: string; code?: string } | null>(null);
  const [submitSuccess, setSubmitSuccess] = useState<AlertReviewResult | null>(null);

  const [auditEntries, setAuditEntries] = useState<AuditLogEntry[]>([]);
  const [auditLoading, setAuditLoading] = useState(false);
  const [auditError, setAuditError] = useState<string | null>(null);
  const [auditReloadToken, setAuditReloadToken] = useState(0);

  const isOpen = Boolean(alert) || loading || Boolean(errorMessage);
  const alertId = alert?.id ?? null;

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) {
      return;
    }
    if (isOpen && !dialog.open) {
      setShowRawJson(false);
      dialog.showModal();
    } else if (!isOpen && dialog.open) {
      dialog.close();
    }
  }, [isOpen]);

  useEffect(() => {
    setReviewNote('');
    setPendingDecision(null);
    setValidationError(null);
    setSubmitError(null);
    setSubmitSuccess(null);
  }, [alertId]);

  useEffect(() => {
    if (!alertId) {
      setAuditEntries([]);
      setAuditError(null);
      setAuditLoading(false);
      return;
    }

    let active = true;
    const controller = new AbortController();
    setAuditLoading(true);
    setAuditError(null);

    listAuditLogs(
      { entity_type: 'alert', entity_id: alertId, limit: 20, offset: 0 },
      controller.signal,
    )
      .then((res) => {
        if (active) {
          setAuditEntries(res.audit_logs);
        }
      })
      .catch((err) => {
        if (active && !isAbortError(err)) {
          setAuditError(getErrorMessage(err, 'Unable to load review history.'));
        }
      })
      .finally(() => {
        if (active) {
          setAuditLoading(false);
        }
      });

    return () => {
      active = false;
      controller.abort();
    };
  }, [alertId, auditReloadToken]);

  const trimmedNote = reviewNote.trim();
  const noteRuneCount = countUnicodeRunes(trimmedNote);
  const isPending = alert?.status === 'pending';

  const handleChooseDecision = useCallback(
    (decision: AlertReviewDecision) => {
      setSubmitError(null);
      setSubmitSuccess(null);
      if (!trimmedNote) {
        setValidationError('A review note is required before confirming or dismissing an alert.');
        setPendingDecision(null);
        return;
      }
      if (noteRuneCount > MAX_REVIEW_NOTE_CHARS) {
        setValidationError(`Review note must not exceed ${MAX_REVIEW_NOTE_CHARS} characters.`);
        setPendingDecision(null);
        return;
      }
      setValidationError(null);
      setPendingDecision(decision);
    },
    [trimmedNote, noteRuneCount],
  );

  const handleSubmitReview = useCallback(async () => {
    if (!alert || !pendingDecision || submitting) {
      return;
    }
    if (!trimmedNote || noteRuneCount > MAX_REVIEW_NOTE_CHARS) {
      setValidationError(
        !trimmedNote
          ? 'A review note is required before submitting.'
          : `Review note must not exceed ${MAX_REVIEW_NOTE_CHARS} characters.`,
      );
      setPendingDecision(null);
      return;
    }

    setSubmitting(true);
    setSubmitError(null);
    setValidationError(null);

    try {
      const result = await reviewAlert(alert.id, {
        decision: pendingDecision,
        note: trimmedNote,
      });
      setSubmitSuccess(result);
      setPendingDecision(null);
      setReviewNote('');
      setAuditReloadToken((t) => t + 1);
      onAlertReviewed?.(alert.id, result);
    } catch (err) {
      if (err instanceof PayGuardApiError && err.status === 409) {
        setSubmitError({
          code: err.code,
          message:
            'This alert was already finalized with a different decision or note. Refreshed to show the latest persisted state.',
        });
        setPendingDecision(null);
        setAuditReloadToken((t) => t + 1);
        await onRefreshAlert?.(alert.id);
      } else {
        setSubmitError({
          code: err instanceof PayGuardApiError ? err.code : undefined,
          message: getErrorMessage(err, 'Failed to submit alert review decision.'),
        });
      }
    } finally {
      setSubmitting(false);
    }
  }, [alert, pendingDecision, submitting, trimmedNote, noteRuneCount, onAlertReviewed, onRefreshAlert]);

  const riskAssessment = alert?.detection_details?.risk_assessment;

  return (
    <dialog
      ref={dialogRef}
      aria-labelledby="alert-details-title"
      onClose={onClose}
      onClick={(e) => {
        if (e.target === dialogRef.current) {
          onClose();
        }
      }}
      className="m-auto max-h-[90dvh] w-[min(46rem,calc(100dvw-2rem))] overflow-y-auto rounded-2xl border border-[#E2E8F0] bg-white p-0 text-[#1E293B] shadow-2xl"
    >
      <div className="sticky top-0 z-10 flex items-start justify-between gap-4 border-b border-[#E2E8F0] bg-white px-6 py-4">
        <div>
          <p className="text-[11px] font-semibold tracking-wider text-[#64748B] uppercase">
            {isPending ? 'Alert Investigation · Manual Review' : 'Alert Investigation · Finalized'}
          </p>
          <h1 id="alert-details-title" className="mt-0.5 text-lg font-semibold text-[#0F172A]">
            {alert ? `Alert #${alert.id} — ${formatAlertType(alert.alert_type)}` : 'Alert Details'}
          </h1>
        </div>
        <button
          type="button"
          onClick={onClose}
          aria-label="Close alert details"
          className="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-[#E2E8F0] text-[#64748B] hover:bg-slate-50 hover:text-[#1E293B]"
        >
          <X className="h-4 w-4" aria-hidden="true" />
        </button>
      </div>

      <div className="space-y-5 px-6 py-5">
        {loading ? (
          <p className="py-8 text-center text-sm text-[#64748B]">Loading alert evidence…</p>
        ) : errorMessage ? (
          <div role="alert" className="rounded-lg border border-rose-200 bg-rose-50 p-4 text-sm text-rose-900">
            {errorMessage}
          </div>
        ) : alert ? (
          <>
            <div className="flex flex-wrap items-center gap-2">
              <SeverityBadge severity={alert.severity} />
              <StatusBadge status={alert.status} kind="alert" />
              <span className="tabular-nums rounded-full border border-[#E2E8F0] bg-[#F8FAFC] px-2.5 py-0.5 text-xs font-semibold text-[#0F172A]">
                Risk Score: {alert.risk_score}/100
              </span>
              {alert.rule_code ? (
                <span className="rounded-full border border-blue-200 bg-blue-50 px-2.5 py-0.5 font-mono text-xs font-medium text-blue-800">
                  {alert.rule_code}
                </span>
              ) : null}
            </div>

            <div className="rounded-xl border border-[#E2E8F0] bg-[#F8FAFC] p-4">
              <h2 className="text-[11px] font-semibold tracking-wider text-[#64748B] uppercase">
                Explanation
              </h2>
              <p className="mt-1.5 text-sm leading-relaxed text-[#1E293B]">{alert.reason}</p>
              <p className="mt-2 text-xs text-[#64748B]">
                Alerts flag potential duplicate payments or anomalies for analyst review. Confirming
                an alert records analyst acceptance of the finding; it does not establish legal
                fraud, block payments, initiate refunds, or alter transaction records.
              </p>
            </div>

            <div>
              <h2 className="text-xs font-semibold tracking-wider text-[#64748B] uppercase">
                Transaction References & Audit Timestamps
              </h2>
              <dl className="mt-2 grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                <EvidenceRow
                  label="Primary Transaction Reference"
                  value={`${alert.external_transaction_id} (internal #${alert.transaction_id})`}
                  mono
                />
                <EvidenceRow
                  label="Related Transaction Reference"
                  value={
                    alert.related_external_transaction_id
                      ? `${alert.related_external_transaction_id} (internal #${alert.related_transaction_id ?? '—'})`
                      : 'None (single-transaction rule)'
                  }
                  mono
                />
                <EvidenceRow label="Created At" value={formatTimestamp(alert.created_at)} />
                <EvidenceRow label="Updated At" value={formatTimestamp(alert.updated_at)} />
              </dl>
            </div>

            <section
              aria-labelledby="alert-review-heading"
              className="rounded-xl border border-[#E2E8F0] bg-white p-4"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 id="alert-review-heading" className="text-xs font-semibold tracking-wider text-[#64748B] uppercase">
                  Manual Review Decision
                </h2>
                <span className="rounded-md bg-[#F8FAFC] px-2 py-0.5 font-mono text-[11px] text-[#64748B] ring-1 ring-[#E2E8F0]">
                  Actor: local-reviewer (Simulated MVP)
                </span>
              </div>

              {submitSuccess ? (
                <div
                  role="status"
                  className="mt-3 flex items-start gap-2.5 rounded-lg border border-emerald-200 bg-emerald-50 p-3 text-xs text-emerald-900"
                >
                  <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-700" aria-hidden="true" />
                  <div>
                    <p className="font-semibold">
                      Alert #{submitSuccess.alert_id} marked as{' '}
                      {formatAlertStatus(submitSuccess.status)}
                      {submitSuccess.replayed ? ' (idempotent replay)' : ''}
                    </p>
                    <p className="mt-0.5 text-emerald-800">
                      Committed atomically at {formatTimestamp(submitSuccess.reviewed_at)} by{' '}
                      <code className="font-mono">{submitSuccess.actor}</code>.
                    </p>
                  </div>
                </div>
              ) : null}

              {submitError ? (
                <div
                  role="alert"
                  className="mt-3 flex items-start gap-2.5 rounded-lg border border-rose-200 bg-rose-50 p-3 text-xs text-rose-900"
                >
                  <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-rose-600" aria-hidden="true" />
                  <div>
                    <p className="font-semibold">
                      Review could not be completed{submitError.code ? ` (${submitError.code})` : ''}
                    </p>
                    <p className="mt-0.5">{submitError.message}</p>
                  </div>
                </div>
              ) : null}

              {isPending ? (
                <div className="mt-3 space-y-3">
                  <div>
                    <div className="flex items-center justify-between gap-2">
                      <label htmlFor="review-note-input" className="block text-xs font-medium text-[#1E293B]">
                        Review Justification Note <span className="text-rose-600">*</span>
                      </label>
                      <span
                        className={`tabular-nums text-[11px] ${
                          noteRuneCount > MAX_REVIEW_NOTE_CHARS ? 'font-semibold text-rose-600' : 'text-[#64748B]'
                        }`}
                      >
                        {noteRuneCount}/{MAX_REVIEW_NOTE_CHARS}
                      </span>
                    </div>
                    <textarea
                      id="review-note-input"
                      rows={3}
                      value={reviewNote}
                      disabled={submitting}
                      onChange={(e) => {
                        setReviewNote(e.target.value);
                        setValidationError(null);
                      }}
                      placeholder="Document invoice verification, ERP checks, or vendor confirmation details…"
                      className="mt-1.5 w-full rounded-lg border border-[#E2E8F0] bg-[#F8FAFC] px-3 py-2 text-sm text-[#1E293B] placeholder:text-[#64748B] focus:border-[#0D9488] focus:bg-white focus:outline-none disabled:opacity-60"
                    />
                    {validationError ? (
                      <p role="alert" className="mt-1 text-xs font-medium text-rose-600">
                        {validationError}
                      </p>
                    ) : null}
                  </div>

                  {pendingDecision ? (
                    <div className="rounded-xl border border-amber-200 bg-amber-50/70 p-3.5 text-xs text-slate-900">
                      <p className="font-semibold text-[#0F172A]">
                        Confirm Final Review Submission
                      </p>
                      <dl className="mt-2 space-y-1.5">
                        <div className="flex flex-wrap gap-2">
                          <dt className="font-medium text-[#64748B]">Alert ID:</dt>
                          <dd className="tabular-nums font-semibold text-[#0F172A]">#{alert.id}</dd>
                        </div>
                        <div className="flex flex-wrap gap-2">
                          <dt className="font-medium text-[#64748B]">Selected Decision:</dt>
                          <dd className="font-semibold text-[#0F172A]">
                            {pendingDecision === 'confirmed' ? 'Confirm Alert' : 'Dismiss Alert'}
                          </dd>
                        </div>
                        <div>
                          <dt className="font-medium text-[#64748B]">Review Note:</dt>
                          <dd className="mt-0.5 rounded border border-amber-200/80 bg-white px-2.5 py-1.5 text-[#1E293B] whitespace-pre-wrap">
                            {trimmedNote}
                          </dd>
                        </div>
                      </dl>
                      <p className="mt-2.5 text-[11px] text-amber-900">
                        Finality notice: Review decisions are final in this MVP. Once submitted,
                        this alert cannot be reopened or edited.
                      </p>
                      <div className="mt-3 flex flex-wrap items-center gap-2">
                        <button
                          type="button"
                          disabled={submitting}
                          onClick={handleSubmitReview}
                          className="inline-flex min-h-9 items-center gap-1.5 rounded-lg bg-[#0D9488] px-3.5 py-1.5 text-xs font-semibold text-white transition-colors duration-150 hover:bg-teal-700 disabled:cursor-not-allowed disabled:opacity-60"
                        >
                          <span>{submitting ? 'Submitting decision…' : 'Submit Decision'}</span>
                        </button>
                        <button
                          type="button"
                          disabled={submitting}
                          onClick={() => setPendingDecision(null)}
                          className="inline-flex min-h-9 items-center rounded-lg border border-[#E2E8F0] bg-white px-3 py-1.5 text-xs font-medium text-[#1E293B] hover:bg-slate-50 disabled:opacity-60"
                        >
                          Cancel
                        </button>
                      </div>
                    </div>
                  ) : (
                    <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
                      <p className="text-[11px] text-[#64748B]">
                        Decisions are final in this MVP and logged atomically in the audit trail.
                      </p>
                      <div className="flex flex-wrap items-center gap-2">
                        <button
                          type="button"
                          disabled={submitting}
                          onClick={() => handleChooseDecision('dismissed')}
                          className="inline-flex min-h-9 items-center gap-1.5 rounded-lg border border-rose-200 bg-rose-50 px-3.5 py-1.5 text-xs font-semibold text-rose-800 transition-colors duration-150 hover:bg-rose-100 disabled:opacity-60"
                        >
                          <XCircle className="h-3.5 w-3.5" aria-hidden="true" />
                          <span>Dismiss Alert</span>
                        </button>
                        <button
                          type="button"
                          disabled={submitting}
                          onClick={() => handleChooseDecision('confirmed')}
                          className="inline-flex min-h-9 items-center gap-1.5 rounded-lg bg-[#0D9488] px-3.5 py-1.5 text-xs font-semibold text-white transition-colors duration-150 hover:bg-teal-700 disabled:opacity-60"
                        >
                          <CheckCircle2 className="h-3.5 w-3.5" aria-hidden="true" />
                          <span>Confirm Alert</span>
                        </button>
                      </div>
                    </div>
                  )}
                </div>
              ) : (
                <div className="mt-3 flex items-start gap-2.5 rounded-lg border border-[#E2E8F0] bg-[#F8FAFC] p-3 text-xs text-[#1E293B]">
                  <Info className="mt-0.5 h-4 w-4 shrink-0 text-[#64748B]" aria-hidden="true" />
                  <div>
                    <p className="font-semibold text-[#0F172A]">
                      Decision finalized: {formatAlertStatus(alert.status)}
                    </p>
                    <p className="mt-0.5 text-[#64748B]">
                      Confirmed and dismissed alerts are terminal in this MVP. Reopening or editing
                      completed review notes is disabled.
                    </p>
                  </div>
                </div>
              )}
            </section>

            <section aria-labelledby="review-history-heading">
              <div className="flex items-center gap-1.5">
                <History className="h-4 w-4 text-[#0D9488]" aria-hidden="true" />
                <h2 id="review-history-heading" className="text-xs font-semibold tracking-wider text-[#64748B] uppercase">
                  Review Audit History
                </h2>
              </div>

              {auditLoading ? (
                <p className="mt-2 text-xs text-[#64748B]">Loading review history…</p>
              ) : auditError ? (
                <div className="mt-2 rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-xs text-rose-900">
                  {auditError}
                </div>
              ) : auditEntries.length === 0 ? (
                <p className="mt-2 rounded-lg border border-[#E2E8F0] bg-[#F8FAFC] px-3 py-2.5 text-xs text-[#64748B]">
                  No review audit entries recorded for this alert yet.
                </p>
              ) : (
                <ul className="mt-2 space-y-2">
                  {auditEntries.map((entry) => (
                    <li
                      key={entry.id}
                      className="rounded-xl border border-[#E2E8F0] bg-[#F8FAFC] p-3 text-xs"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-semibold text-[#0F172A]">
                            {entry.previous_status
                              ? `${formatAlertStatus(entry.previous_status)} → ${formatAlertStatus(entry.new_status ?? '')}`
                              : entry.action}
                          </span>
                          {entry.new_status ? <StatusBadge status={entry.new_status} kind="alert" /> : null}
                        </div>
                        <span className="tabular-nums text-[#64748B]">
                          {formatTimestamp(entry.created_at)}
                        </span>
                      </div>
                      <p className="mt-1.5 text-sm text-[#1E293B] whitespace-pre-wrap">
                        {entry.note || entry.details}
                      </p>
                      <p className="mt-1.5 text-[11px] text-[#64748B]">
                        Reviewer: <code className="font-mono text-[#0F172A]">{entry.actor}</code>{' '}
                        (simulated local reviewer) · Audit Log #{entry.id}
                      </p>
                    </li>
                  ))}
                </ul>
              )}
            </section>

            <div>
              <h2 className="text-xs font-semibold tracking-wider text-[#64748B] uppercase">
                Detection Evidence
              </h2>
              <div className="mt-2">
                <StructuredEvidence alert={alert} />
              </div>
            </div>

            <div>
              <div className="flex items-center gap-1.5">
                <ShieldCheck className="h-4 w-4 text-[#0D9488]" aria-hidden="true" />
                <h2 className="text-xs font-semibold tracking-wider text-[#64748B] uppercase">
                  Explainable Risk Scoring
                </h2>
              </div>

              {riskAssessment ? (
                <div className="mt-2 space-y-3 rounded-xl border border-[#E2E8F0] bg-white p-4">
                  <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-[#64748B]">
                    <span>
                      Policy Version:{' '}
                      <code className="rounded bg-[#F8FAFC] px-1.5 py-0.5 font-mono text-[#0F172A] ring-1 ring-[#E2E8F0]">
                        {riskAssessment.policy_version}
                      </code>
                    </span>
                    <span className="tabular-nums">
                      Raw Score: <strong className="text-[#1E293B]">{riskAssessment.raw_score}</strong> → Final Score:{' '}
                      <strong className="text-[#0F172A]">{riskAssessment.final_score}/100</strong>
                      {riskAssessment.clamped ? ' (clamped to 100)' : ''}
                    </span>
                  </div>

                  {Array.isArray(riskAssessment.factors) && riskAssessment.factors.length > 0 ? (
                    <div className="table-scroll-region">
                      <table className="min-w-full border-collapse text-left text-xs">
                        <thead className="border-b border-[#E2E8F0] text-[#64748B] uppercase">
                          <tr>
                            <th scope="col" className="py-2 pr-3 font-semibold">
                              Factor
                            </th>
                            <th scope="col" className="py-2 pr-3 font-semibold">
                              Criteria
                            </th>
                            <th scope="col" className="py-2 pr-3 text-right font-semibold">
                              Weight
                            </th>
                            <th scope="col" className="py-2 text-right font-semibold">
                              Awarded
                            </th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-[#E2E8F0]/80">
                          {riskAssessment.factors.map((factor, idx) => (
                            <tr key={`${factor.code}-${idx}`}>
                              <td className="py-2 pr-3 font-mono font-medium text-[#0F172A]">
                                {factor.code}
                              </td>
                              <td className="py-2 pr-3 text-[#1E293B]">{factor.description}</td>
                              <td className="tabular-nums py-2 pr-3 text-right text-[#64748B]">
                                +{factor.configured_weight}
                              </td>
                              <td className="tabular-nums py-2 text-right font-semibold">
                                <span
                                  className={
                                    factor.awarded_points > 0 ? 'text-[#0D9488]' : 'text-slate-400'
                                  }
                                >
                                  +{factor.awarded_points}
                                </span>
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  ) : null}
                </div>
              ) : (
                <div className="mt-2 flex items-start gap-2.5 rounded-xl border border-[#E2E8F0] bg-[#F8FAFC] p-4 text-sm text-[#1E293B]">
                  <Info className="mt-0.5 h-4 w-4 shrink-0 text-[#64748B]" aria-hidden="true" />
                  <div>
                    <p className="font-medium text-[#0F172A]">
                      Stored Score: {alert.risk_score}/100 ({alert.severity})
                    </p>
                    <p className="mt-0.5 text-xs text-[#64748B]">
                      Detailed risk factor breakdown is unavailable for this alert because it was
                      created under a legacy pre-Day 5 provisional scoring policy.
                    </p>
                  </div>
                </div>
              )}
            </div>

            <div>
              <button
                type="button"
                aria-expanded={showRawJson}
                onClick={() => setShowRawJson((prev) => !prev)}
                className="inline-flex min-h-8 items-center gap-1.5 text-xs font-medium text-[#64748B] hover:text-[#1E293B]"
              >
                {showRawJson ? (
                  <ChevronDown className="h-3.5 w-3.5" aria-hidden="true" />
                ) : (
                  <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />
                )}
                <span>{showRawJson ? 'Hide raw detection payload' : 'View raw detection payload'}</span>
              </button>

              {showRawJson ? (
                <pre className="mt-2 max-h-60 overflow-auto rounded-lg border border-[#E2E8F0] bg-[#0F172A] p-3 font-mono text-xs text-slate-100">
                  {JSON.stringify(alert.detection_details ?? {}, null, 2)}
                </pre>
              ) : null}
            </div>
          </>
        ) : null}
      </div>
    </dialog>
  );
}
