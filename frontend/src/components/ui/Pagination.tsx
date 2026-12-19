import { ChevronLeft, ChevronRight } from 'lucide-react';

export interface PaginationProps {
  total: number;
  limit: number;
  offset: number;
  onPageChange: (nextOffset: number) => void;
  onLimitChange?: (nextLimit: number) => void;
  disabled?: boolean;
}

export function Pagination({
  total,
  limit,
  offset,
  onPageChange,
  onLimitChange,
  disabled = false,
}: PaginationProps) {
  const currentPage = Math.floor(offset / limit) + 1;
  const totalPages = Math.max(1, Math.ceil(total / limit));
  const startItem = total === 0 ? 0 : offset + 1;
  const endItem = Math.min(total, offset + limit);

  const canPrev = !disabled && offset > 0;
  const canNext = !disabled && offset + limit < total;

  return (
    <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[#E2E8F0] bg-white px-4 py-2.5 text-sm text-[#64748B]">
      <p className="tabular-nums text-xs sm:text-sm">
        Showing <span className="font-semibold text-[#1E293B]">{startItem}</span>–
        <span className="font-semibold text-[#1E293B]">{endItem}</span> of{' '}
        <span className="font-semibold text-[#1E293B]">{total.toLocaleString('en-IN')}</span>
      </p>

      <div className="flex flex-wrap items-center gap-3">
        {onLimitChange ? (
          <label className="flex items-center gap-2 text-xs text-[#64748B]">
            <span>Rows</span>
            <select
              value={limit}
              disabled={disabled}
              onChange={(e) => onLimitChange(Number(e.target.value))}
              aria-label="Rows per page"
              className="min-h-8 rounded-lg border border-[#E2E8F0] bg-white px-2 py-1 text-xs font-medium text-[#1E293B]"
            >
              <option value={10}>10</option>
              <option value={20}>20</option>
              <option value={50}>50</option>
            </select>
          </label>
        ) : null}

        <div className="flex items-center gap-1.5">
          <button
            type="button"
            disabled={!canPrev}
            onClick={() => onPageChange(Math.max(0, offset - limit))}
            className="inline-flex min-h-8 items-center gap-1 rounded-lg border border-[#E2E8F0] bg-white px-2.5 py-1 text-xs font-medium text-[#1E293B] transition-colors duration-150 hover:bg-slate-50 disabled:cursor-not-allowed disabled:opacity-45"
          >
            <ChevronLeft className="h-3.5 w-3.5" aria-hidden="true" />
            <span>Previous</span>
          </button>

          <span className="tabular-nums px-2 text-xs font-medium text-[#1E293B]">
            Page {currentPage} of {totalPages}
          </span>

          <button
            type="button"
            disabled={!canNext}
            onClick={() => onPageChange(offset + limit)}
            className="inline-flex min-h-8 items-center gap-1 rounded-lg border border-[#E2E8F0] bg-white px-2.5 py-1 text-xs font-medium text-[#1E293B] transition-colors duration-150 hover:bg-slate-50 disabled:cursor-not-allowed disabled:opacity-45"
          >
            <span>Next</span>
            <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />
          </button>
        </div>
      </div>
    </div>
  );
}
