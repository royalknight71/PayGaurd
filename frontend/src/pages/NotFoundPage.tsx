import { Link } from 'react-router-dom';
import { ArrowLeft, Compass } from 'lucide-react';

export function NotFoundPage() {
  return (
    <div className="flex flex-col items-center justify-center rounded-xl border border-[#E2E8F0] bg-white px-6 py-16 text-center shadow-xs">
      <span
        className="inline-flex h-12 w-12 items-center justify-center rounded-full bg-slate-100 text-[#64748B]"
        aria-hidden="true"
      >
        <Compass className="h-6 w-6" />
      </span>
      <h1 id="main-content" tabIndex={-1} className="mt-4 text-xl font-semibold text-[#0F172A]">
        Page Not Found
      </h1>
      <p className="mt-1.5 max-w-md text-sm text-[#64748B]">
        The requested PayGuard dashboard route does not exist.
      </p>
      <Link
        to="/"
        className="mt-5 inline-flex min-h-9 items-center gap-1.5 rounded-lg bg-[#0F172A] px-4 py-2 text-xs font-semibold text-white transition-colors duration-150 hover:bg-slate-800"
      >
        <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
        <span>Return to Overview</span>
      </Link>
    </div>
  );
}
