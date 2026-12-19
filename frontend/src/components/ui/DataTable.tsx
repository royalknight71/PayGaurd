import type { ReactNode } from 'react';

export interface DataTableColumn<T> {
  key: string;
  header: string;
  align?: 'left' | 'right';
  render: (row: T) => ReactNode;
  className?: string;
}

export interface DataTableProps<T> {
  caption: string;
  regionLabelId: string;
  columns: DataTableColumn<T>[];
  rows: T[];
  getRowKey: (row: T) => string | number;
  selectedRowKey?: string | number | null;
  onRowClick?: (row: T) => void;
  compact?: boolean;
}

export function DataTable<T>({
  caption,
  regionLabelId,
  columns,
  rows,
  getRowKey,
  selectedRowKey,
  onRowClick,
  compact = false,
}: DataTableProps<T>) {
  const cellPad = compact ? 'px-3.5 py-2.5' : 'px-4 py-3';

  return (
    <div
      tabIndex={0}
      role="region"
      aria-labelledby={regionLabelId}
      className="table-scroll-region rounded-xl border border-[#E2E8F0] bg-white"
    >
      <table className="min-w-full border-collapse text-left text-sm">
        <caption className="visually-hidden">{caption}</caption>
        <thead className="border-b border-[#E2E8F0] bg-[#F8FAFC] text-[11px] font-semibold tracking-wider text-[#64748B] uppercase">
          <tr>
            {columns.map((col) => (
              <th
                key={col.key}
                scope="col"
                className={`${cellPad} whitespace-nowrap ${col.align === 'right' ? 'text-right' : 'text-left'} ${col.className ?? ''}`}
              >
                {col.header}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-[#E2E8F0]/80 bg-white">
          {rows.map((row) => {
            const key = getRowKey(row);
            const isSelected = selectedRowKey !== null && selectedRowKey !== undefined && key === selectedRowKey;

            return (
              <tr
                key={key}
                onClick={onRowClick ? () => onRowClick(row) : undefined}
                className={`transition-colors duration-150 ${
                  isSelected
                    ? 'bg-teal-50/70'
                    : onRowClick
                      ? 'cursor-pointer hover:bg-slate-50'
                      : 'hover:bg-slate-50/70'
                }`}
              >
                {columns.map((col) => (
                  <td
                    key={col.key}
                    className={`${cellPad} align-middle text-[#1E293B] ${col.align === 'right' ? 'text-right' : 'text-left'} ${col.className ?? ''}`}
                  >
                    {col.render(row)}
                  </td>
                ))}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
