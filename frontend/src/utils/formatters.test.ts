import { describe, expect, it } from 'vitest';
import {
  formatAlertStatus,
  formatAlertType,
  formatDurationSeconds,
  formatFileSize,
  formatMinorAmount,
  formatRuleCode,
  formatSeverity,
} from './formatters';
import { MAX_CSV_FILE_BYTES, validateCsvFile } from './validation';

describe('formatMinorAmount', () => {
  it('formats standard INR minor-unit strings without floating-point rounding', () => {
    expect(formatMinorAmount('500000', 'INR')).toBe('₹5,000.00');
    expect(formatMinorAmount('125075', 'INR')).toBe('₹1,250.75');
    expect(formatMinorAmount('10000000', 'INR')).toBe('₹1,00,000.00');
    expect(formatMinorAmount('5', 'INR')).toBe('₹0.05');
    expect(formatMinorAmount('0', 'INR')).toBe('₹0.00');
  });

  it('preserves exact digits for 64-bit values exceeding JS Number.MAX_SAFE_INTEGER', () => {
    expect(formatMinorAmount('9007199254740999', 'INR')).toBe('₹9,00,71,99,25,47,409.99');
  });

  it('handles invalid or missing inputs gracefully', () => {
    expect(formatMinorAmount(null, 'INR')).toBe('—');
    expect(formatMinorAmount(undefined, 'INR')).toBe('—');
    expect(formatMinorAmount('not-a-number', 'INR')).toBe('—');
  });
});

describe('domain label formatters', () => {
  it('maps alert types, severities, statuses, and rule codes', () => {
    expect(formatAlertType('exact_duplicate')).toBe('Exact Duplicate');
    expect(formatAlertType('near_duplicate')).toBe('Near Duplicate');
    expect(formatAlertType('rule_anomaly')).toBe('Rule-Based Anomaly');

    expect(formatSeverity('low')).toBe('Low');
    expect(formatSeverity('medium')).toBe('Medium');
    expect(formatSeverity('high')).toBe('High');
    expect(formatSeverity('critical')).toBe('Critical');

    expect(formatAlertStatus('pending')).toBe('Pending Review');
    expect(formatAlertStatus('confirmed')).toBe('Confirmed');
    expect(formatRuleCode('HIGH_PAYMENT_FREQUENCY')).toBe('High Payment Frequency');
    expect(formatRuleCode('UNUSUAL_PAYMENT_AMOUNT')).toBe('Unusual Payment Amount');

    expect(formatFileSize(1536)).toBe('1.5 KiB');
    expect(formatDurationSeconds(90000)).toBe('1d 1h');
  });
});

describe('validateCsvFile', () => {
  it('accepts valid non-empty CSV files up to 5 MiB', () => {
    const file = new File(['a,b\n1,2\n'], 'transactions.csv', { type: 'text/csv' });
    expect(validateCsvFile(file)).toEqual({ valid: true });
  });

  it('rejects non-CSV, empty, and oversized files', () => {
    const txt = new File(['hello'], 'notes.txt', { type: 'text/plain' });
    expect(validateCsvFile(txt).valid).toBe(false);

    const empty = new File([], 'empty.csv', { type: 'text/csv' });
    expect(validateCsvFile(empty).valid).toBe(false);

    const big = new File([new Uint8Array(MAX_CSV_FILE_BYTES + 1)], 'huge.csv', { type: 'text/csv' });
    expect(validateCsvFile(big).valid).toBe(false);
  });
});
