import { useRef, useState, type DragEvent } from 'react';
import { FileSpreadsheet, Loader2, Upload, X } from 'lucide-react';
import { formatFileSize } from '../../utils/formatters';
import { validateCsvFile } from '../../utils/validation';

export interface FileUploadProps {
  uploading: boolean;
  onUpload: (file: File) => Promise<void>;
}

export function FileUpload({ uploading, onUpload }: FileUploadProps) {
  const inputRef = useRef<HTMLInputElement>(null);
  const [selectedFile, setSelectedFile] = useState<File | null>(null);
  const [validationError, setValidationError] = useState<string | null>(null);
  const [dragActive, setDragActive] = useState(false);

  const handleFileSelection = (file: File | null | undefined) => {
    if (!file) {
      return;
    }
    const check = validateCsvFile(file);
    setSelectedFile(file);
    setValidationError(check.valid ? null : (check.error ?? 'Invalid CSV file.'));
  };

  const handleDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    e.stopPropagation();
    setDragActive(false);
    if (uploading) {
      return;
    }
    handleFileSelection(e.dataTransfer.files?.[0]);
  };

  const handleClear = () => {
    setSelectedFile(null);
    setValidationError(null);
    if (inputRef.current) {
      inputRef.current.value = '';
    }
  };

  const handleSubmit = async () => {
    if (!selectedFile || uploading) {
      return;
    }
    const check = validateCsvFile(selectedFile);
    if (!check.valid) {
      setValidationError(check.error ?? 'Invalid CSV file.');
      return;
    }
    await onUpload(selectedFile);
  };

  const canSubmit = Boolean(selectedFile) && !validationError && !uploading;

  return (
    <section
      aria-labelledby="csv-upload-heading"
      className="rounded-xl border border-[#E2E8F0] bg-white p-5"
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h2 id="csv-upload-heading" className="text-sm font-semibold text-[#1E293B]">
            Import Transaction CSV
          </h2>
          <p className="mt-0.5 text-xs text-[#64748B]">
            UTF-8 CSV up to 5 MiB (10,000 rows). Required columns:{' '}
            <code className="rounded bg-slate-100 px-1.5 py-0.5 text-[11px] text-[#1E293B]">
              external_transaction_id, vendor_id, vendor_name, invoice_reference, amount, currency,
              transaction_timestamp
            </code>
          </p>
        </div>
      </div>

      <div
        onDragEnter={(e) => {
          e.preventDefault();
          if (!uploading) setDragActive(true);
        }}
        onDragOver={(e) => {
          e.preventDefault();
          if (!uploading) setDragActive(true);
        }}
        onDragLeave={(e) => {
          e.preventDefault();
          setDragActive(false);
        }}
        onDrop={handleDrop}
        className={`mt-3.5 flex flex-col items-center justify-center rounded-xl border-2 border-dashed px-5 py-6 text-center transition-colors duration-150 ${
          dragActive
            ? 'border-[#0D9488] bg-teal-50/50'
            : 'border-[#E2E8F0] bg-[#F8FAFC] hover:border-slate-300'
        }`}
      >
        <span className="inline-flex h-10 w-10 items-center justify-center rounded-full border border-[#E2E8F0] bg-white text-[#0D9488]">
          <Upload className="h-4 w-4" aria-hidden="true" />
        </span>
        <p className="mt-2.5 text-sm font-medium text-[#1E293B]">
          Drag and drop a CSV file here, or select from disk
        </p>
        <p className="mt-0.5 text-xs text-[#64748B]">
          INR currency only · SHA-256 file-level idempotency
        </p>

        <div className="mt-3.5">
          <button
            type="button"
            disabled={uploading}
            onClick={() => inputRef.current?.click()}
            className="inline-flex min-h-9 cursor-pointer items-center gap-2 rounded-lg border border-[#E2E8F0] bg-white px-3.5 py-1.5 text-xs font-semibold text-[#1E293B] transition-colors duration-150 hover:bg-slate-50 disabled:pointer-events-none disabled:opacity-50"
          >
            <FileSpreadsheet className="h-3.5 w-3.5 text-[#0D9488]" aria-hidden="true" />
            <span>Choose CSV File</span>
          </button>
          <input
            ref={inputRef}
            type="file"
            accept=".csv,text/csv"
            disabled={uploading}
            aria-label="Choose CSV file"
            onChange={(e) => {
              const file = e.target.files?.[0];
              // Reset so choosing the same file again still emits a change event.
              e.target.value = '';
              handleFileSelection(file);
            }}
            className="hidden"
          />
        </div>
      </div>

      {selectedFile ? (
        <div className="mt-3.5 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-[#E2E8F0] bg-[#F8FAFC] px-4 py-2.5">
          <div className="flex min-w-0 items-center gap-3">
            <FileSpreadsheet className="h-4 w-4 shrink-0 text-[#0D9488]" aria-hidden="true" />
            <div className="min-w-0">
              <p className="truncate text-sm font-medium text-[#1E293B]">{selectedFile.name}</p>
              <p className="tabular-nums text-xs text-[#64748B]">
                {formatFileSize(selectedFile.size)}
              </p>
            </div>
          </div>

          <div className="flex items-center gap-2">
            <button
              type="button"
              disabled={uploading}
              onClick={handleClear}
              aria-label="Clear selected file"
              className="inline-flex min-h-9 items-center gap-1 rounded-lg border border-[#E2E8F0] bg-white px-3 py-1.5 text-xs font-medium text-[#1E293B] hover:bg-slate-50 disabled:opacity-50"
            >
              <X className="h-3.5 w-3.5" aria-hidden="true" />
              <span>Clear</span>
            </button>

            <button
              type="button"
              disabled={!canSubmit}
              onClick={() => void handleSubmit()}
              className="inline-flex min-h-9 items-center gap-2 rounded-lg bg-[#0F172A] px-4 py-1.5 text-xs font-semibold text-white transition-colors duration-150 hover:bg-slate-800 disabled:cursor-not-allowed disabled:opacity-45"
            >
              {uploading ? (
                <>
                  <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                  <span>Uploading…</span>
                </>
              ) : (
                <>
                  <Upload className="h-3.5 w-3.5 text-teal-300" aria-hidden="true" />
                  <span>Upload CSV</span>
                </>
              )}
            </button>
          </div>
        </div>
      ) : null}

      {validationError ? (
        <p role="alert" className="mt-3 text-xs font-medium text-rose-700">
          {validationError}
        </p>
      ) : null}
    </section>
  );
}
