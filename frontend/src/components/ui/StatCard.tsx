import type { ReactNode } from 'react';

export interface StatCardProps {
  label: string;
  value: number | string;
  subtitle?: string;
  icon: ReactNode;
  accent?: 'slate' | 'blue' | 'teal' | 'amber' | 'red';
  emphasized?: boolean;
}

const ACCENT_MAP: Record<NonNullable<StatCardProps['accent']>, string> = {
  slate: 'bg-slate-100 text-slate-700 border-[#E2E8F0]',
  blue: 'bg-blue-50 text-blue-700 border-blue-200',
  teal: 'bg-teal-50 text-[#0D9488] border-teal-200',
  amber: 'bg-amber-50 text-amber-700 border-amber-200',
  red: 'bg-rose-50 text-rose-700 border-rose-200',
};

const EMPHASIS_BORDER_MAP: Record<NonNullable<StatCardProps['accent']>, string> = {
  slate: 'border-l-[#64748B]',
  blue: 'border-l-blue-600',
  teal: 'border-l-[#0D9488]',
  amber: 'border-l-amber-500',
  red: 'border-l-rose-600',
};

export function StatCard({
  label,
  value,
  subtitle,
  icon,
  accent = 'slate',
  emphasized = false,
}: StatCardProps) {
  return (
    <div
      className={`rounded-xl border border-[#E2E8F0] bg-white p-4 transition-colors duration-150 ${
        emphasized ? `border-l-[3px] ${EMPHASIS_BORDER_MAP[accent]}` : ''
      }`}
    >
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <p className="text-[11px] font-semibold tracking-wider text-[#64748B] uppercase">
            {label}
          </p>
          <p className="tabular-nums mt-1.5 text-2xl font-semibold tracking-tight text-[#1E293B]">
            {typeof value === 'number' ? value.toLocaleString('en-IN') : value}
          </p>
          {subtitle ? <p className="mt-1 text-xs text-[#64748B]">{subtitle}</p> : null}
        </div>
        <span
          className={`inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border ${ACCENT_MAP[accent]}`}
          aria-hidden="true"
        >
          {icon}
        </span>
      </div>
    </div>
  );
}
