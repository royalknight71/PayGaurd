import { useEffect, useState, type ReactNode } from 'react';
import { useLocation } from 'react-router-dom';
import { useBackendStatus } from '../../hooks/useBackendStatus';
import { Header } from './Header';
import { Sidebar } from './Sidebar';

const ROUTE_TITLES: Record<string, string> = {
  '/': 'Overview',
  '/transactions': 'Transactions',
  '/detection': 'Detection Center',
  '/alerts': 'Alerts',
  '/audit-logs': 'Audit Trail',
};

export interface AppLayoutProps {
  children: ReactNode;
}

export function AppLayout({ children }: AppLayoutProps) {
  const location = useLocation();
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);
  const { loading, readiness, lastSyncedAt, refresh } = useBackendStatus();

  const sectionTitle = ROUTE_TITLES[location.pathname] ?? 'Page Not Found';

  useEffect(() => {
    document.title = `${sectionTitle} | PayGuard`;
  }, [sectionTitle]);

  return (
    <div className="flex min-h-screen bg-[#F8FAFC] text-[#1E293B]">
      <a
        href="#main-content"
        className="visually-hidden z-50 rounded-md bg-[#0D9488] px-4 py-2 text-sm font-medium text-white focus:fixed focus:top-3 focus:left-3"
      >
        Skip to main content
      </a>

      <Sidebar
        collapsed={sidebarCollapsed}
        onToggleCollapse={() => setSidebarCollapsed((prev) => !prev)}
        mobileOpen={mobileMenuOpen}
        onCloseMobile={() => setMobileMenuOpen(false)}
      />

      <div className="flex min-w-0 flex-1 flex-col">
        <Header
          sectionTitle={sectionTitle}
          readiness={readiness}
          lastSyncedAt={lastSyncedAt}
          checkingStatus={loading}
          onRefreshStatus={refresh}
          onOpenMobileMenu={() => setMobileMenuOpen(true)}
        />

        <main className="mx-auto w-full max-w-[1440px] flex-1 px-4 py-5 sm:px-6 lg:px-7">
          {children}
        </main>
      </div>
    </div>
  );
}
