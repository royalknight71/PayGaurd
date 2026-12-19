import { CheckCircle2, Menu, RefreshCw, ServerOff, WifiOff } from 'lucide-react';
import type { ReadinessCheckResult } from '../../api/client';

export interface HeaderProps {
  sectionTitle: string;
  readiness: ReadinessCheckResult;
  lastSyncedAt: string | null;
  checkingStatus: boolean;
  onRefreshStatus: () => void;
  onOpenMobileMenu: () => void;
}

function formatSyncTime(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return '';
  }
  return new Intl.DateTimeFormat('en-IN', {
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
    timeZone: 'UTC',
  }).format(date);
}

export function Header({
  sectionTitle,
  readiness,
  lastSyncedAt,
  checkingStatus,
  onRefreshStatus,
  onOpenMobileMenu,
}: HeaderProps) {
  const statusBadge = (() => {
    if (checkingStatus) {
      return {
        classes: 'border-[#E2E8F0] bg-slate-100 text-[#1E293B]',
        Icon: RefreshCw,
        spin: true,
        label: 'Checking API…',
        shortLabel: 'Checking…',
      };
    }
    if (readiness.statusLabel === 'connected') {
      return {
        classes: 'border-emerald-200 bg-emerald-50 text-emerald-800',
        Icon: CheckCircle2,
        spin: false,
        label: readiness.detail,
        shortLabel: 'Connected',
      };
    }
    if (readiness.statusLabel === 'degraded') {
      return {
        classes: 'border-amber-200 bg-amber-50 text-amber-900',
        Icon: ServerOff,
        spin: false,
        label: readiness.detail,
        shortLabel: 'DB Down',
      };
    }
    return {
      classes: 'border-rose-200 bg-rose-50 text-rose-800',
      Icon: WifiOff,
      spin: false,
      label: readiness.detail,
      shortLabel: 'Offline',
    };
  })();

  const { Icon } = statusBadge;
  const formattedSync = lastSyncedAt ? formatSyncTime(lastSyncedAt) : '';

  return (
    <header className="sticky top-0 z-20 flex h-14 shrink-0 items-center justify-between gap-4 border-b border-[#E2E8F0] bg-white/95 px-4 backdrop-blur-xs sm:px-6 lg:px-8">
      <div className="flex min-w-0 items-center gap-3">
        <button
          type="button"
          onClick={onOpenMobileMenu}
          aria-label="Open navigation menu"
          className="inline-flex h-9 w-9 items-center justify-center rounded-lg border border-[#E2E8F0] bg-white text-[#1E293B] hover:bg-slate-50 lg:hidden"
        >
          <Menu className="h-4 w-4" aria-hidden="true" />
        </button>

        <div className="flex min-w-0 items-center gap-2">
          <span className="text-xs font-semibold tracking-wide text-[#0D9488] uppercase lg:hidden">
            PayGuard
          </span>
          <span className="text-slate-300 lg:hidden" aria-hidden="true">
            /
          </span>
          <span className="truncate text-sm font-semibold text-[#1E293B]">{sectionTitle}</span>
        </div>
      </div>

      <div className="flex items-center gap-2.5">
        {formattedSync ? (
          <span className="tabular-nums hidden text-xs text-[#64748B] md:inline">
            Checked {formattedSync} UTC
          </span>
        ) : null}

        <div
          className={`inline-flex min-h-8 items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-medium ${statusBadge.classes}`}
          role="status"
          aria-live="polite"
        >
          <Icon
            className={`h-3.5 w-3.5 shrink-0 ${statusBadge.spin ? 'animate-spin' : ''}`}
            aria-hidden="true"
          />
          <span className="hidden sm:inline">{statusBadge.label}</span>
          <span className="sm:hidden">{statusBadge.shortLabel}</span>
        </div>

        <button
          type="button"
          onClick={onRefreshStatus}
          disabled={checkingStatus}
          aria-label="Refresh backend connectivity status"
          title="Refresh backend connectivity"
          className="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-[#E2E8F0] bg-white text-[#64748B] transition-colors duration-150 hover:bg-slate-50 hover:text-[#1E293B] disabled:opacity-60"
        >
          <RefreshCw
            className={`h-3.5 w-3.5 ${checkingStatus ? 'animate-spin' : ''}`}
            aria-hidden="true"
          />
        </button>
      </div>
    </header>
  );
}
