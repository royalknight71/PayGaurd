import type {
  Alert,
  AlertListResult,
  AlertReviewRequest,
  AlertReviewResult,
  AnomalyDetectionSummary,
  ApiErrorEnvelope,
  AuditLogListResult,
  BatchListResult,
  DashboardSummary,
  ExactDetectionSummary,
  FuzzyDetectionSummary,
  HealthResponse,
  ImportResult,
  IngestionBatch,
  ReadyResponse,
  TransactionListResult,
} from '../types/api';

export class PayGuardApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly isNetworkError: boolean;

  constructor(status: number, code: string, message: string, isNetworkError = false) {
    super(message);
    this.name = 'PayGuardApiError';
    this.status = status;
    this.code = code;
    this.isNetworkError = isNetworkError;
  }
}

export function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === 'AbortError';
}

export function getErrorMessage(err: unknown, fallback = 'An unexpected error occurred.'): string {
  if (err instanceof PayGuardApiError) {
    return err.message;
  }
  if (err instanceof Error && err.message) {
    return err.message;
  }
  return fallback;
}

async function parseErrorResponse(res: Response): Promise<PayGuardApiError> {
  const contentType = res.headers.get('content-type') || '';
  if (contentType.includes('application/json')) {
    try {
      const payload = (await res.json()) as Partial<ApiErrorEnvelope>;
      if (payload?.error?.code && payload?.error?.message) {
        return new PayGuardApiError(res.status, payload.error.code, payload.error.message);
      }
    } catch {
      // Fall through to status-based error when JSON body is malformed.
    }
  } else {
    // Drain body safely without exposing raw HTML/proxy errors.
    try {
      await res.text();
    } catch {
      // Ignore read errors.
    }
  }

  if (res.status === 502 || res.status === 503 || res.status === 504) {
    return new PayGuardApiError(
      res.status,
      'BACKEND_UNAVAILABLE',
      'PayGuard backend API is currently unreachable or unavailable. Please verify the Go server is running.',
      true,
    );
  }

  return new PayGuardApiError(
    res.status,
    'HTTP_ERROR',
    `Request failed with HTTP status ${res.status}.`,
  );
}

async function requestJson<T>(url: string, init?: RequestInit): Promise<T> {
  let response: Response;
  try {
    response = await fetch(url, init);
  } catch (err) {
    if (isAbortError(err)) {
      throw err;
    }
    throw new PayGuardApiError(
      0,
      'NETWORK_ERROR',
      'Unable to connect to the PayGuard backend API. Verify the server and network connection.',
      true,
    );
  }

  if (!response.ok) {
    throw await parseErrorResponse(response);
  }

  try {
    return (await response.json()) as T;
  } catch {
    throw new PayGuardApiError(
      response.status,
      'INVALID_JSON_RESPONSE',
      'Received an invalid response format from the PayGuard API.',
    );
  }
}

function buildQueryString(params: Record<string, string | number | undefined>): string {
  const searchParams = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === '') {
      continue;
    }
    searchParams.set(key, String(value));
  }
  const qs = searchParams.toString();
  return qs ? `?${qs}` : '';
}

export async function getHealth(signal?: AbortSignal): Promise<HealthResponse> {
  return requestJson<HealthResponse>('/health', { signal });
}

export interface ReadinessCheckResult {
  backendReachable: boolean;
  databaseConnected: boolean;
  statusLabel: 'connected' | 'degraded' | 'offline';
  detail: string;
}

export async function checkBackendReadiness(signal?: AbortSignal): Promise<ReadinessCheckResult> {
  let response: Response;
  try {
    response = await fetch('/ready', { signal });
  } catch (err) {
    if (isAbortError(err)) {
      throw err;
    }
    return {
      backendReachable: false,
      databaseConnected: false,
      statusLabel: 'offline',
      detail: 'Backend unreachable',
    };
  }

  const contentType = response.headers.get('content-type') || '';
  if (contentType.includes('application/json')) {
    try {
      const data = (await response.json()) as Partial<ReadyResponse>;
      if (response.ok && data.database === 'connected') {
        return {
          backendReachable: true,
          databaseConnected: true,
          statusLabel: 'connected',
          detail: 'API & PostgreSQL connected',
        };
      }
      if (data.status === 'not_ready' || data.database === 'unavailable') {
        return {
          backendReachable: true,
          databaseConnected: false,
          statusLabel: 'degraded',
          detail: 'API up, database unavailable',
        };
      }
    } catch {
      // Fall through to HTTP status check.
    }
  }

  if (response.status >= 502 && response.status <= 504) {
    return {
      backendReachable: false,
      databaseConnected: false,
      statusLabel: 'offline',
      detail: 'Backend unreachable',
    };
  }

  return {
    backendReachable: response.ok,
    databaseConnected: response.ok,
    statusLabel: response.ok ? 'connected' : 'degraded',
    detail: response.ok ? 'API connected' : `Status ${response.status}`,
  };
}

export async function getDashboardSummary(signal?: AbortSignal): Promise<DashboardSummary> {
  return requestJson<DashboardSummary>('/api/v1/dashboard/summary', { signal });
}

export interface ListTransactionsParams {
  limit?: number;
  offset?: number;
  search?: string;
}

export async function listTransactions(
  params: ListTransactionsParams,
  signal?: AbortSignal,
): Promise<TransactionListResult> {
  const qs = buildQueryString({
    limit: params.limit,
    offset: params.offset,
    search: params.search?.trim(),
  });
  return requestJson<TransactionListResult>(`/api/v1/transactions${qs}`, { signal });
}

export async function importTransactionsCsv(file: File, signal?: AbortSignal): Promise<ImportResult> {
  const formData = new FormData();
  formData.append('file', file);
  // Do NOT set Content-Type manually so the browser sets the multipart boundary.
  return requestJson<ImportResult>('/api/v1/transactions/import', {
    method: 'POST',
    body: formData,
    signal,
  });
}

export interface ListBatchesParams {
  limit?: number;
  offset?: number;
}

export async function listIngestionBatches(
  params: ListBatchesParams,
  signal?: AbortSignal,
): Promise<BatchListResult> {
  const qs = buildQueryString({
    limit: params.limit,
    offset: params.offset,
  });
  return requestJson<BatchListResult>(`/api/v1/ingestion/batches${qs}`, { signal });
}

export async function getIngestionBatch(batchId: number, signal?: AbortSignal): Promise<IngestionBatch> {
  return requestJson<IngestionBatch>(`/api/v1/ingestion/batches/${batchId}`, { signal });
}

export async function runExactDetection(): Promise<ExactDetectionSummary> {
  return requestJson<ExactDetectionSummary>('/api/v1/detection/exact', {
    method: 'POST',
  });
}

export async function runFuzzyDetection(): Promise<FuzzyDetectionSummary> {
  return requestJson<FuzzyDetectionSummary>('/api/v1/detection/fuzzy', {
    method: 'POST',
  });
}

export async function runAnomalyDetection(): Promise<AnomalyDetectionSummary> {
  return requestJson<AnomalyDetectionSummary>('/api/v1/detection/anomalies', {
    method: 'POST',
  });
}

export interface ListAlertsParams {
  limit?: number;
  offset?: number;
  alert_type?: string;
  severity?: string;
  status?: string;
  search?: string;
}

export async function listAlerts(params: ListAlertsParams, signal?: AbortSignal): Promise<AlertListResult> {
  const qs = buildQueryString({
    limit: params.limit,
    offset: params.offset,
    alert_type: params.alert_type,
    severity: params.severity,
    status: params.status,
    search: params.search?.trim(),
  });
  return requestJson<AlertListResult>(`/api/v1/alerts${qs}`, { signal });
}

export async function getAlert(alertId: number, signal?: AbortSignal): Promise<Alert> {
  return requestJson<Alert>(`/api/v1/alerts/${alertId}`, { signal });
}

export async function reviewAlert(
  alertId: number,
  payload: AlertReviewRequest,
  signal?: AbortSignal,
): Promise<AlertReviewResult> {
  return requestJson<AlertReviewResult>(`/api/v1/alerts/${alertId}/review`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
    signal,
  });
}

export interface ListAuditLogsParams {
  limit?: number;
  offset?: number;
  entity_type?: string;
  entity_id?: number;
}

export async function listAuditLogs(
  params: ListAuditLogsParams,
  signal?: AbortSignal,
): Promise<AuditLogListResult> {
  const qs = buildQueryString({
    limit: params.limit,
    offset: params.offset,
    entity_type: params.entity_type,
    entity_id: params.entity_id,
  });
  return requestJson<AuditLogListResult>(`/api/v1/audit-logs${qs}`, { signal });
}

export interface ExportAlertsCsvParams {
  alert_type?: string;
  severity?: string;
  status?: string;
  search?: string;
}

export interface ExportAlertsCsvResult {
  blob: Blob;
  filename: string;
  rowCount?: number;
}

function parseAttachmentFilename(headerValue: string | null, fallback: string): string {
  if (!headerValue) {
    return fallback;
  }
  const match = /filename="?([^";]+)"?/i.exec(headerValue);
  return match?.[1]?.trim() || fallback;
}

export async function exportAlertsCsv(
  params: ExportAlertsCsvParams,
  signal?: AbortSignal,
): Promise<ExportAlertsCsvResult> {
  const qs = buildQueryString({
    alert_type: params.alert_type,
    severity: params.severity,
    status: params.status,
    search: params.search?.trim(),
  });

  let response: Response;
  try {
    response = await fetch(`/api/v1/reports/alerts.csv${qs}`, { signal });
  } catch (err) {
    if (isAbortError(err)) {
      throw err;
    }
    throw new PayGuardApiError(
      0,
      'NETWORK_ERROR',
      'Unable to connect to the PayGuard backend API. Verify the server and network connection.',
      true,
    );
  }

  if (!response.ok) {
    throw await parseErrorResponse(response);
  }

  const blob = await response.blob();
  const filename = parseAttachmentFilename(
    response.headers.get('content-disposition'),
    'payguard-alerts-report.csv',
  );
  const rawCount = response.headers.get('x-export-row-count');
  const parsedCount = rawCount ? Number(rawCount) : undefined;
  return {
    blob,
    filename,
    rowCount: parsedCount !== undefined && Number.isFinite(parsedCount) ? parsedCount : undefined,
  };
}
