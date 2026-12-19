import { Loader2 } from 'lucide-react';

export interface LoadingStateProps {
  label?: string;
}

export function LoadingState({ label = 'Loading financial monitoring data…' }: LoadingStateProps) {
  return (
    <div
      className="flex flex-col items-center justify-center rounded-xl border border-slate-200 bg-white px-6 py-12 text-center shadow-xs"
      role="status"
      aria-live="polite"
    >
      <Loader2 className="h-7 w-7 animate-spin text-teal-600" aria-hidden="true" />
      <p className="mt-3 text-sm font-medium text-slate-700">{label}</p>
    </div>
  );
}
