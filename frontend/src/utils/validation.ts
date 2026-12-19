export const MAX_CSV_FILE_BYTES = 5 * 1024 * 1024; // 5 MiB aligned with backend Limit

export interface FileValidationResult {
  valid: boolean;
  error?: string;
}

export function validateCsvFile(file: File | null | undefined): FileValidationResult {
  if (!file) {
    return { valid: false, error: 'Please choose a CSV file to upload.' };
  }

  const lowerName = file.name.toLowerCase();
  if (!lowerName.endsWith('.csv')) {
    return {
      valid: false,
      error: `Unsupported file format "${file.name}". Only .csv files are accepted.`,
    };
  }

  if (file.size === 0) {
    return {
      valid: false,
      error: 'The selected CSV file is empty (0 bytes).',
    };
  }

  if (file.size > MAX_CSV_FILE_BYTES) {
    return {
      valid: false,
      error: 'CSV file exceeds the 5 MiB upload size limit.',
    };
  }

  return { valid: true };
}
