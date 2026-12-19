import { AlertCircle, AlertTriangle, Info, ShieldAlert } from 'lucide-react';
import { formatSeverity } from '../../utils/formatters';

export interface SeverityBadgeProps {
  severity: string;
}

const SEVERITY_STYLES: Record<string, { classes: string; Icon: typeof Info }> = {
  low: {
    classes: 'bg-sky-50 text-sky-800 border-sky-200',
    Icon: Info,
  },
  medium: {
    classes: 'bg-amber-50 text-amber-800 border-amber-200',
    Icon: AlertCircle,
  },
  high: {
    classes: 'bg-orange-50 text-orange-800 border-orange-200',
    Icon: AlertTriangle,
  },
  critical: {
    classes: 'bg-rose-50 text-rose-800 border-rose-200',
    Icon: ShieldAlert,
  },
};

export function SeverityBadge({ severity }: SeverityBadgeProps) {
  const normalized = severity.toLowerCase();
  const config = SEVERITY_STYLES[normalized] ?? {
    classes: 'bg-slate-100 text-slate-700 border-slate-200',
    Icon: Info,
  };
  const { classes, Icon } = config;

  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs font-medium whitespace-nowrap ${classes}`}
    >
      <Icon className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
      <span>{formatSeverity(normalized)}</span>
    </span>
  );
}
