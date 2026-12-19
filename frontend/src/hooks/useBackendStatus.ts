import { useCallback, useEffect, useState } from 'react';
import { checkBackendReadiness, isAbortError, type ReadinessCheckResult } from '../api/client';

export interface BackendStatusState {
  loading: boolean;
  readiness: ReadinessCheckResult;
  lastSyncedAt: string | null;
  refresh: () => void;
}

const INITIAL_STATE: ReadinessCheckResult = {
  backendReachable: false,
  databaseConnected: false,
  statusLabel: 'offline',
  detail: 'Checking connectivity…',
};

export function useBackendStatus(pollIntervalMs = 30000): BackendStatusState {
  const [loading, setLoading] = useState(true);
  const [readiness, setReadiness] = useState<ReadinessCheckResult>(INITIAL_STATE);
  const [lastSyncedAt, setLastSyncedAt] = useState<string | null>(null);
  const [refreshTick, setRefreshTick] = useState(0);

  const refresh = useCallback(() => {
    setLoading(true);
    setRefreshTick((tick) => tick + 1);
  }, []);

  useEffect(() => {
    let active = true;
    const controller = new AbortController();

    async function runCheck() {
      try {
        const result = await checkBackendReadiness(controller.signal);
        if (active) {
          setReadiness(result);
          if (result.backendReachable && result.databaseConnected) {
            setLastSyncedAt(new Date().toISOString());
          }
          setLoading(false);
        }
      } catch (err) {
        if (!isAbortError(err) && active) {
          setReadiness({
            backendReachable: false,
            databaseConnected: false,
            statusLabel: 'offline',
            detail: 'Backend unreachable',
          });
          setLoading(false);
        }
      }
    }

    void runCheck();
    const timer = window.setInterval(() => {
      void runCheck();
    }, pollIntervalMs);

    return () => {
      active = false;
      controller.abort();
      window.clearInterval(timer);
    };
  }, [pollIntervalMs, refreshTick]);

  return { loading, readiness, lastSyncedAt, refresh };
}
