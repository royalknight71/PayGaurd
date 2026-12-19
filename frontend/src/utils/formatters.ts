/**
 * Formats an integer string using Indian numbering system grouping (e.g. "1234567" -> "12,34,567")
 * without converting to floating-point numbers.
 */
function formatIndianIntegerDigits(digits: string): string {
  const normalized = digits.replace(/^0+(?=\d)/, '') || '0';
  if (normalized.length <= 3) {
    return normalized;
  }
  const lastThree = normalized.slice(-3);
  const rest = normalized.slice(0, -3);
  const pairs: string[] = [];
  for (let i = rest.length; i > 0; i -= 2) {
    const start = Math.max(0, i - 2);
    pairs.unshift(rest.slice(start, i));
  }
  return `${pairs.join(',')},${lastThree}`;
}

/**
 * Formats a minor-unit monetary value (paise) into a human-readable currency string
 * using BigInt and pure string manipulation—never binary floating-point arithmetic.
 */
export function formatMinorAmount(
  amountMinor: string | number | bigint | undefined | null,
  currency = 'INR',
): string {
  if (amountMinor === undefined || amountMinor === null) {
    return '—';
  }

  let value: bigint;
  try {
    if (typeof amountMinor === 'bigint') {
      value = amountMinor;
    } else if (typeof amountMinor === 'number') {
      if (!Number.isFinite(amountMinor) || !Number.isInteger(amountMinor)) {
        return '—';
      }
      value = BigInt(amountMinor);
    } else {
      const trimmed = amountMinor.trim();
      if (!/^-?\d+$/.test(trimmed)) {
        return '—';
      }
      value = BigInt(trimmed);
    }
  } catch {
    return '—';
  }

  const isNegative = value < 0n;
  const absValue = isNegative ? -value : value;
  const rawDigits = absValue.toString().padStart(3, '0');
  const integerDigits = rawDigits.slice(0, -2);
  const fractionalDigits = rawDigits.slice(-2);

  const upperCurrency = currency.trim().toUpperCase() || 'INR';
  const groupedInteger =
    upperCurrency === 'INR'
      ? formatIndianIntegerDigits(integerDigits)
      : integerDigits.replace(/\B(?=(\d{3})+(?!\d))/g, ',');

  const prefix = upperCurrency === 'INR' ? '₹' : `${upperCurrency} `;
  return `${isNegative ? '-' : ''}${prefix}${groupedInteger}.${fractionalDigits}`;
}

export function formatFileSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) {
    return '0 B';
  }
  if (bytes < 1024) {
    return `${bytes} B`;
  }
  if (bytes < 1024 * 1024) {
    return `${(bytes / 1024).toFixed(1)} KiB`;
  }
  return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
}

export function formatTimestamp(iso: string | undefined | null): string {
  if (!iso) {
    return '—';
  }
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return iso;
  }
  return new Intl.DateTimeFormat('en-IN', {
    year: 'numeric',
    month: 'short',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
    timeZone: 'UTC',
  }).format(date) + ' UTC';
}

export function formatDurationSeconds(seconds: number | undefined | null): string {
  if (seconds === undefined || seconds === null || !Number.isFinite(seconds) || seconds < 0) {
    return '—';
  }
  if (seconds < 60) {
    return `${seconds}s`;
  }
  if (seconds < 3600) {
    const mins = Math.floor(seconds / 60);
    const remSec = seconds % 60;
    return remSec > 0 ? `${mins}m ${remSec}s` : `${mins}m`;
  }
  if (seconds < 86400) {
    const hrs = Math.floor(seconds / 3600);
    const remMin = Math.floor((seconds % 3600) / 60);
    return remMin > 0 ? `${hrs}h ${remMin}m` : `${hrs}h`;
  }
  const days = Math.floor(seconds / 86400);
  const remHrs = Math.floor((seconds % 86400) / 3600);
  return remHrs > 0 ? `${days}d ${remHrs}h` : `${days}d`;
}

export function formatAlertType(alertType: string): string {
  switch (alertType) {
    case 'exact_duplicate':
      return 'Exact Duplicate';
    case 'near_duplicate':
      return 'Near Duplicate';
    case 'rule_anomaly':
      return 'Rule-Based Anomaly';
    default:
      return alertType;
  }
}

export function formatSeverity(severity: string): string {
  switch (severity) {
    case 'low':
      return 'Low';
    case 'medium':
      return 'Medium';
    case 'high':
      return 'High';
    case 'critical':
      return 'Critical';
    default:
      return severity;
  }
}

export function formatAlertStatus(status: string): string {
  switch (status) {
    case 'pending':
      return 'Pending Review';
    case 'confirmed':
      return 'Confirmed';
    case 'dismissed':
      return 'Dismissed';
    default:
      return status;
  }
}

export function formatBatchStatus(status: string): string {
  switch (status) {
    case 'completed':
      return 'Completed';
    case 'processing':
      return 'Processing';
    case 'failed':
      return 'Failed';
    default:
      return status;
  }
}

export function formatRuleCode(ruleCode: string | undefined | null): string {
  switch (ruleCode) {
    case 'HIGH_PAYMENT_FREQUENCY':
      return 'High Payment Frequency';
    case 'UNUSUAL_PAYMENT_AMOUNT':
      return 'Unusual Payment Amount';
    default:
      return ruleCode || '—';
  }
}
