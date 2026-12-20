export interface ApiErrorBody {
  code: string;
  message: string;
}

export interface ApiErrorEnvelope {
  error: ApiErrorBody;
}

export interface HealthResponse {
  status: string;
  service: string;
}

export interface ReadyResponse {
  status: 'ready' | 'not_ready' | string;
  database: 'connected' | 'unavailable' | string;
}

export interface AlertTypeCounts {
  exact_duplicate: number;
  near_duplicate: number;
  rule_anomaly: number;
}

export interface AlertSeverityCounts {
  low: number;
  medium: number;
  high: number;
  critical: number;
}

export interface DashboardSummary {
  total_transactions: number;
  total_ingestion_batches: number;
  total_alerts: number;
  pending_alerts: number;
  confirmed_alerts: number;
  dismissed_alerts: number;
  high_and_critical_alerts: number;
  alerts_by_type: AlertTypeCounts;
  alerts_by_severity: AlertSeverityCounts;
}

export interface TransactionRecord {
  id: number;
  ingestion_batch_id: number;
  external_transaction_id: string;
  vendor_id: string;
  vendor_name: string;
  invoice_reference: string;
  normalized_invoice_reference: string;
  /** Decimal string of minor units (paise) to preserve full 64-bit integer precision. */
  amount_minor: string;
  currency: string;
  transaction_timestamp: string;
  created_at: string;
}

export interface TransactionListResult {
  transactions: TransactionRecord[];
  limit: number;
  offset: number;
  total: number;
}

export interface IngestionBatch {
  batch_id: number;
  original_filename: string;
  file_hash: string;
  status: 'processing' | 'completed' | 'failed' | string;
  total_rows: number;
  accepted_rows: number;
  rejected_rows: number;
  created_at: string;
  completed_at?: string;
}

export interface BatchListResult {
  batches: IngestionBatch[];
  limit: number;
  offset: number;
  total: number;
}

export interface RowError {
  record_number: number;
  field: string;
  code: string;
  message: string;
}

export interface ImportResult {
  batch_id: number;
  status: string;
  replayed: boolean;
  total_rows: number;
  accepted_rows: number;
  rejected_rows: number;
  errors?: RowError[];
  errors_truncated?: boolean;
}

export interface ExactDetectionSummary {
  status: string;
  transactions_scanned: number;
  duplicate_groups: number;
  candidate_pairs: number;
  alerts_created: number;
  alerts_already_existing: number;
}

export interface FuzzyDetectionSummary {
  status: string;
  transactions_scanned: number;
  candidate_groups: number;
  candidate_pairs_examined: number;
  exact_matches_skipped: number;
  similarity_comparisons: number;
  near_duplicate_pairs: number;
  alerts_created: number;
  alerts_already_existing: number;
}

export interface AnomalyDetectionSummary {
  status: string;
  transactions_scanned: number;
  vendor_groups: number;
  rules_evaluated: number;
  high_payment_frequency_candidates: number;
  unusual_payment_amount_candidates: number;
  anomaly_candidates: number;
  alerts_created: number;
  alerts_already_existing: number;
}

export type AlertType = 'exact_duplicate' | 'near_duplicate' | 'rule_anomaly';
export type AlertSeverity = 'low' | 'medium' | 'high' | 'critical';
export type AlertStatus = 'pending' | 'confirmed' | 'dismissed';

export interface RiskFactor {
  code: string;
  description: string;
  configured_weight: number;
  awarded_points: number;
}

export interface RiskAssessment {
  policy_version: string;
  factors: RiskFactor[];
  raw_score: number;
  final_score: number;
  clamped: boolean;
  severity: AlertSeverity | string;
}

export interface DetectionDetails {
  algorithm?: string;
  rule_code?: string;
  vendor_id?: string;
  currency?: string;
  amount_minor?: number | string;
  matched_fields?: string[];
  normalized_invoice_reference?: string;
  normalized_invoice_reference_a?: string;
  normalized_invoice_reference_b?: string;
  edit_distance?: number;
  similarity_percent?: number;
  similarity_threshold_percent?: number;
  max_edit_distance?: number;
  time_difference_seconds?: number;
  max_time_window_days?: number;
  minimum_invoice_length?: number;
  window_hours?: number;
  payment_count?: number;
  minimum_payment_count?: number;
  window_start?: string;
  window_end?: string;
  earliest_qualifying_timestamp?: string;
  current_amount_minor?: number | string;
  historical_median_minor?: number | string;
  historical_payment_count?: number;
  minimum_historical_payments?: number;
  maximum_historical_payments?: number;
  lookback_days?: number;
  amount_multiplier?: number;
  display_amount_ratio?: number;
  minimum_amount_multiplier?: number;
  minimum_amount_minor?: number | string;
  median_policy?: string;
  risk_assessment?: RiskAssessment;
  [key: string]: unknown;
}

export interface Alert {
  id: number;
  alert_type: AlertType | string;
  transaction_id: number;
  related_transaction_id?: number;
  external_transaction_id: string;
  related_external_transaction_id?: string;
  rule_code?: string;
  risk_score: number;
  severity: AlertSeverity | string;
  status: AlertStatus | string;
  reason: string;
  detection_details?: DetectionDetails | null;
  created_at: string;
  updated_at: string;
}

export interface AlertListResult {
  alerts: Alert[];
  limit: number;
  offset: number;
  total: number;
}

export type AlertReviewDecision = 'confirmed' | 'dismissed';

export interface AlertReviewRequest {
  decision: AlertReviewDecision;
  note: string;
}

export interface AlertReviewResult {
  alert_id: number;
  previous_status: AlertStatus | string;
  status: AlertStatus | string;
  actor: string;
  note: string;
  reviewed_at: string;
  replayed: boolean;
}

export interface AuditLogEntry {
  id: number;
  entity_type: string;
  entity_id: number;
  action: string;
  actor: string;
  previous_status?: string;
  new_status?: string;
  note?: string;
  details: string;
  created_at: string;
}

export interface AuditLogListResult {
  audit_logs: AuditLogEntry[];
  limit: number;
  offset: number;
  total: number;
}
