import { CheckCircle2, Clock, Copy, XCircle } from 'lucide-react';
import { formatAlertStatus, formatBatchStatus } from '../../utils/formatters';

export interface StatusBadgeProps {
  status: string;
  kind?: 'alert' | 'batch' | 'replay';
}

export function StatusBadge({ status, kind = 'alert' }: StatusBadgeProps) {
  const normalized = status.toLowerCase();

  if (kind === 'replay') {
    return (
      <span className="inline-flex items-center gap-1.5 rounded-full border border-teal-200 bg-teal-50 px-2.5 py-0.5 text-xs font-medium text-teal-800 whitespace-nowrap">
        <Copy className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
        <span>Idempotent Replay</span>
      </span>
    );
  }

  const label = kind === 'batch' ? formatBatchStatus(normalized) : formatAlertStatus(normalized);

  if (normalized === 'completed' || normalized === 'confirmed') {
    return (
      <span className="inline-flex items-center gap-1.5 rounded-full border border-emerald-200 bg-emerald-50 px-2.5 py-0.5 text-xs font-medium text-emerald-800 whitespace-nowrap">
        <CheckCircle2 className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
        <span>{label}</span>
      </span>
    );
  }

  if (normalized === 'failed' || normalized === 'dismissed') {
    return (
      <span className="inline-flex items-center gap-1.5 rounded-full border border-rose-200 bg-rose-50 px-2.5 py-0.5 text-xs font-medium text-rose-800 whitespace-nowrap">
        <XCircle className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
        <span>{label}</span>
      </span>
    );
  }

  return (
    <span className="inline-flex items-center gap-1.5 rounded-full border border-slate-200 bg-slate-100 px-2.5 py-0.5 text-xs font-medium text-slate-700 whitespace-nowrap">
      <Clock className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
      <span>{label}</span>
    </span>
  );
}
