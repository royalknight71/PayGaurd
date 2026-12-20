import { useEffect, useRef } from 'react';
import { NavLink } from 'react-router-dom';
import {
  Activity,
  AlertTriangle,
  ArrowLeftRight,
  History,
  LayoutDashboard,
  PanelLeftClose,
  PanelLeftOpen,
  ShieldCheck,
  X,
} from 'lucide-react';

interface NavItem {
  to: string;
  label: string;
  icon: typeof LayoutDashboard;
  end?: boolean;
}

const NAV_ITEMS: NavItem[] = [
  { to: '/', label: 'Overview', icon: LayoutDashboard, end: true },
  { to: '/transactions', label: 'Transactions', icon: ArrowLeftRight },
  { to: '/detection', label: 'Detection Center', icon: Activity },
  { to: '/alerts', label: 'Alerts', icon: AlertTriangle },
  { to: '/audit-logs', label: 'Audit Trail', icon: History },
];

export interface SidebarProps {
  collapsed: boolean;
  onToggleCollapse: () => void;
  mobileOpen: boolean;
  onCloseMobile: () => void;
}

function SidebarBrand({ collapsed = false }: { collapsed?: boolean }) {
  return (
    <div
      className={`flex items-center border-b border-slate-800/90 py-4 ${
        collapsed ? 'justify-center px-2' : 'gap-3 px-4'
      }`}
    >
      <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-[#0D9488]/20 text-teal-300 ring-1 ring-[#0D9488]/40">
        <ShieldCheck className="h-5 w-5" aria-hidden="true" />
      </div>
      {!collapsed ? (
        <div className="min-w-0">
          <p className="text-sm font-semibold tracking-tight text-white">PayGuard</p>
          <p className="truncate text-[11px] font-medium text-slate-400">Payment Risk Monitor</p>
        </div>
      ) : null}
    </div>
  );
}

function SidebarLinks({
  collapsed = false,
  onNavigate,
}: {
  collapsed?: boolean;
  onNavigate?: () => void;
}) {
  return (
    <nav aria-label="Primary" className="flex-1 px-2.5 py-4">
      <ul className="space-y-1">
        {NAV_ITEMS.map(({ to, label, icon: Icon, end }) => (
          <li key={to}>
            <NavLink
              to={to}
              end={end}
              onClick={onNavigate}
              title={collapsed ? label : undefined}
              aria-label={collapsed ? label : undefined}
              className={({ isActive }) =>
                `group relative flex min-h-10 items-center rounded-lg text-sm font-medium transition-colors duration-150 ${
                  collapsed ? 'justify-center px-2 py-2' : 'gap-3 px-3 py-2'
                } ${
                  isActive
                    ? 'bg-[#0D9488]/18 text-white ring-1 ring-[#0D9488]/45'
                    : 'text-slate-300 hover:bg-slate-800/80 hover:text-white'
                }`
              }
            >
              {({ isActive }) => (
                <>
                  {isActive && !collapsed ? (
                    <span
                      className="absolute inset-y-1.5 left-0 w-0.5 rounded-r bg-teal-400"
                      aria-hidden="true"
                    />
                  ) : null}
                  <Icon
                    className={`h-4 w-4 shrink-0 ${
                      isActive ? 'text-teal-300' : 'text-slate-400 group-hover:text-slate-200'
                    }`}
                    aria-hidden="true"
                  />
                  {!collapsed ? <span className="truncate">{label}</span> : null}
                </>
              )}
            </NavLink>
          </li>
        ))}
      </ul>
    </nav>
  );
}

function SidebarFooter({
  collapsed = false,
  onToggleCollapse,
}: {
  collapsed?: boolean;
  onToggleCollapse?: () => void;
}) {
  return (
    <div className="border-t border-slate-800/90 p-3">
      {!collapsed ? (
        <div className="mb-2.5 rounded-lg bg-slate-900/70 px-3 py-2 text-[11px] leading-relaxed text-slate-400 ring-1 ring-slate-800">
          <p className="font-medium text-slate-300">Local Dev Environment</p>
          <p className="mt-0.5">Educational FinTech · No auth</p>
        </div>
      ) : null}

      {onToggleCollapse ? (
        <button
          type="button"
          onClick={onToggleCollapse}
          aria-expanded={!collapsed}
          aria-label={collapsed ? 'Expand sidebar' : 'Collapse sidebar'}
          title={collapsed ? 'Expand sidebar' : 'Collapse sidebar'}
          className={`flex min-h-9 w-full items-center rounded-lg px-2.5 py-1.5 text-xs font-medium text-slate-300 transition-colors duration-150 hover:bg-slate-800 hover:text-white ${
            collapsed ? 'justify-center' : 'justify-between'
          }`}
        >
          {!collapsed ? <span>Collapse sidebar</span> : null}
          {collapsed ? (
            <PanelLeftOpen className="h-4 w-4 shrink-0 text-slate-300" aria-hidden="true" />
          ) : (
            <PanelLeftClose className="h-4 w-4 shrink-0 text-slate-400" aria-hidden="true" />
          )}
        </button>
      ) : null}
    </div>
  );
}

export function Sidebar({
  collapsed,
  onToggleCollapse,
  mobileOpen,
  onCloseMobile,
}: SidebarProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) {
      return;
    }

    if (mobileOpen && !dialog.open) {
      dialog.showModal();
    } else if (!mobileOpen && dialog.open) {
      dialog.close();
    }
  }, [mobileOpen]);

  return (
    <>
      <aside
        className={`hidden shrink-0 flex-col border-r border-slate-800 bg-[#0F172A] text-slate-100 transition-[width] duration-150 lg:flex ${
          collapsed ? 'w-[68px]' : 'w-60'
        }`}
      >
        <SidebarBrand collapsed={collapsed} />
        <SidebarLinks collapsed={collapsed} />
        <SidebarFooter collapsed={collapsed} onToggleCollapse={onToggleCollapse} />
      </aside>

      <dialog
        ref={dialogRef}
        aria-label="Primary navigation"
        onClose={onCloseMobile}
        onClick={(e) => {
          if (e.target === dialogRef.current) {
            onCloseMobile();
          }
        }}
        className="m-0 h-full max-h-none w-64 max-w-[85dvw] bg-[#0F172A] p-0 text-slate-100 shadow-2xl lg:hidden"
      >
        <div className="flex h-full flex-col">
          <div className="flex items-center justify-between border-b border-slate-800/90 pr-2.5">
            <div className="flex-1">
              <SidebarBrand />
            </div>
            <button
              type="button"
              onClick={onCloseMobile}
              aria-label="Close navigation menu"
              className="inline-flex h-9 w-9 items-center justify-center rounded-lg text-slate-300 hover:bg-slate-800 hover:text-white"
            >
              <X className="h-4 w-4" aria-hidden="true" />
            </button>
          </div>
          <SidebarLinks onNavigate={onCloseMobile} />
          <SidebarFooter />
        </div>
      </dialog>
    </>
  );
}
