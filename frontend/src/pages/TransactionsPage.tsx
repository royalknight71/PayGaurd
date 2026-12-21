import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { Search, X } from 'lucide-react';
import {
  getErrorMessage,
  importTransactionsCsv,
  isAbortError,
  listTransactions,
  PayGuardApiError,
} from '../api/client';
import { FileUpload } from '../components/features/FileUpload';
import { IngestionResultPanel } from '../components/features/IngestionResultPanel';
import { DataTable, type DataTableColumn } from '../components/ui/DataTable';
import { EmptyState } from '../components/ui/EmptyState';
import { ErrorState } from '../components/ui/ErrorState';
import { LoadingState } from '../components/ui/LoadingState';
import { Pagination } from '../components/ui/Pagination';
import type { ImportResult, TransactionListResult, TransactionRecord } from '../types/api';
import { formatMinorAmount, formatTimestamp } from '../utils/formatters';

export function TransactionsPage() {
  const [uploading, setUploading] = useState(false);
  const [uploadError, setUploadError] = useState<{ message: string; code?: string } | null>(null);
  const [importResult, setImportResult] = useState<ImportResult | null>(null);

  const [searchInput, setSearchInput] = useState('');
  const [appliedSearch, setAppliedSearch] = useState('');
  const [limit, setLimit] = useState(20);
  const [offset, setOffset] = useState(0);
  const [refreshToken, setRefreshToken] = useState(0);

  const [listData, setListData] = useState<TransactionListResult | null>(null);
  const [loadingList, setLoadingList] = useState(true);
  const [listError, setListError] = useState<{ message: string; code?: string } | null>(null);

  const retryList = useCallback(() => {
    setRefreshToken((t) => t + 1);
  }, []);

  useEffect(() => {
    let active = true;
    const controller = new AbortController();

    async function fetchTransactions() {
      setLoadingList(true);
      setListError(null);
      try {
        const result = await listTransactions(
          { limit, offset, search: appliedSearch },
          controller.signal,
        );
        if (!active) {
          return;
        }
        setListData(result);
      } catch (err) {
        if (!active || isAbortError(err)) {
          return;
        }
        setListData(null);
        setListError({
          message: getErrorMessage(err, 'Failed to retrieve stored transactions.'),
          code: err instanceof PayGuardApiError ? err.code : undefined,
        });
      } finally {
        if (active) {
          setLoadingList(false);
        }
      }
    }

    void fetchTransactions();

    return () => {
      active = false;
      controller.abort();
    };
  }, [limit, offset, appliedSearch, refreshToken]);

  const handleUpload = async (file: File) => {
    setUploading(true);
    setUploadError(null);
    setImportResult(null);
    try {
      const outcome = await importTransactionsCsv(file);
      setImportResult(outcome);
      if (!outcome.replayed && outcome.accepted_rows > 0) {
        setOffset(0);
        setRefreshToken((t) => t + 1);
      }
    } catch (err) {
      setUploadError({
        message: getErrorMessage(err, 'CSV upload failed.'),
        code: err instanceof PayGuardApiError ? err.code : undefined,
      });
    } finally {
      setUploading(false);
    }
  };

  const handleSearchSubmit = (e: FormEvent) => {
    e.preventDefault();
    setOffset(0);
    setAppliedSearch(searchInput.trim());
  };

  const handleClearSearch = () => {
    setSearchInput('');
    setOffset(0);
    setAppliedSearch('');
  };

  const columns: DataTableColumn<TransactionRecord>[] = [
    {
      key: 'external_transaction_id',
      header: 'Transaction ID',
      render: (txn) => (
        <span className="font-mono text-xs font-semibold text-[#0F172A]">
          {txn.external_transaction_id}
        </span>
      ),
    },
    {
      key: 'vendor_id',
      header: 'Vendor ID',
      render: (txn) => <span className="font-mono text-xs text-[#64748B]">{txn.vendor_id}</span>,
    },
    {
      key: 'vendor_name',
      header: 'Vendor Name',
      render: (txn) => <span className="font-medium text-[#1E293B]">{txn.vendor_name}</span>,
    },
    {
      key: 'invoice_reference',
      header: 'Invoice Ref',
      render: (txn) => (
        <div>
          <span className="font-mono text-xs text-[#1E293B]">{txn.invoice_reference}</span>
          {txn.normalized_invoice_reference !== txn.invoice_reference ? (
            <p className="font-mono text-[11px] text-[#64748B]">
              norm: {txn.normalized_invoice_reference}
            </p>
          ) : null}
        </div>
      ),
    },
    {
      key: 'amount_minor',
      header: 'Amount',
      align: 'right',
      render: (txn) => (
        <span className="tabular-nums font-semibold text-[#0F172A] whitespace-nowrap">
          {formatMinorAmount(txn.amount_minor, txn.currency)}
        </span>
      ),
    },
    {
      key: 'currency',
      header: 'Currency',
      render: (txn) => (
        <span className="rounded border border-[#E2E8F0] bg-[#F8FAFC] px-1.5 py-0.5 font-mono text-[11px] font-medium text-[#64748B]">
          {txn.currency}
        </span>
      ),
    },
    {
      key: 'transaction_timestamp',
      header: 'Transaction Timestamp',
      render: (txn) => (
        <span className="tabular-nums text-xs text-[#64748B] whitespace-nowrap">
          {formatTimestamp(txn.transaction_timestamp)}
        </span>
      ),
    },
  ];

  return (
    <div className="space-y-5">
      <div>
        <h1 id="main-content" tabIndex={-1} className="text-xl font-semibold tracking-tight text-[#0F172A] sm:text-2xl">
          Transactions & CSV Ingestion
        </h1>
        <p className="mt-0.5 text-xs text-[#64748B] sm:text-sm">
          Upload vendor payment CSV batches and browse persisted INR records with exact minor-unit
          precision.
        </p>
      </div>

      <FileUpload uploading={uploading} onUpload={handleUpload} />

      {uploadError ? (
        <ErrorState title="CSV Import Rejected" message={uploadError.message} code={uploadError.code} />
      ) : null}

      {importResult ? <IngestionResultPanel result={importResult} /> : null}

      <section aria-labelledby="stored-transactions-heading" className="space-y-3">
        <div className="flex flex-wrap items-end justify-between gap-3 rounded-xl border border-[#E2E8F0] bg-white p-4">
          <div>
            <h2 id="stored-transactions-heading" className="text-sm font-semibold text-[#1E293B]">
              Persisted Transactions
            </h2>
            <p className="text-xs text-[#64748B]">
              Ordered by transaction timestamp (newest first).
              {listData ? ` ${listData.total.toLocaleString('en-IN')} matching records.` : ''}
            </p>
          </div>

          <form onSubmit={handleSearchSubmit} className="flex w-full max-w-md items-center gap-2">
            <label htmlFor="txn-search" className="visually-hidden">
              Search transactions by ID, vendor, or invoice reference
            </label>
            <div className="relative flex-1">
              <Search
                className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-[#64748B]"
                aria-hidden="true"
              />
              <input
                id="txn-search"
                type="search"
                maxLength={128}
                value={searchInput}
                onChange={(e) => setSearchInput(e.target.value)}
                placeholder="Search ID, vendor, or invoice…"
                className="min-h-9 w-full rounded-lg border border-[#E2E8F0] bg-[#F8FAFC] pr-3 pl-9 text-sm text-[#1E293B] placeholder:text-[#64748B] focus:bg-white"
              />
            </div>
            <button
              type="submit"
              className="inline-flex min-h-9 items-center rounded-lg bg-[#0F172A] px-3.5 py-1.5 text-xs font-semibold text-white transition-colors duration-150 hover:bg-slate-800"
            >
              Search
            </button>
            {appliedSearch ? (
              <button
                type="button"
                onClick={handleClearSearch}
                aria-label="Clear transaction search"
                className="inline-flex min-h-9 items-center gap-1 rounded-lg border border-[#E2E8F0] bg-white px-2.5 py-1.5 text-xs font-medium text-[#1E293B] hover:bg-slate-50"
              >
                <X className="h-3.5 w-3.5" aria-hidden="true" />
                <span>Clear</span>
              </button>
            ) : null}
          </form>
        </div>

        {loadingList ? (
          <LoadingState label="Loading persisted transactions…" />
        ) : listError ? (
          <ErrorState
            title="Unable to load transactions"
            message={listError.message}
            code={listError.code}
            onRetry={retryList}
          />
        ) : listData && listData.transactions.length === 0 ? (
          <EmptyState
            title={appliedSearch ? 'No matching transactions' : 'No transactions stored yet'}
            description={
              appliedSearch
                ? `No persisted transactions matched "${appliedSearch}".`
                : 'Upload a valid CSV file above to persist vendor payment records.'
            }
            action={
              appliedSearch ? (
                <button
                  type="button"
                  onClick={handleClearSearch}
                  className="rounded-lg border border-[#E2E8F0] bg-white px-3 py-1.5 text-xs font-semibold text-[#1E293B] hover:bg-slate-50"
                >
                  Clear search
                </button>
              ) : undefined
            }
          />
        ) : listData ? (
          <>
            <DataTable
              compact
              caption="Persisted financial transactions"
              regionLabelId="stored-transactions-heading"
              columns={columns}
              rows={listData.transactions}
              getRowKey={(txn) => txn.id}
            />
            <Pagination
              total={listData.total}
              limit={listData.limit}
              offset={listData.offset}
              onPageChange={setOffset}
              onLimitChange={(nextLimit) => {
                setLimit(nextLimit);
                setOffset(0);
              }}
            />
          </>
        ) : null}
      </section>
    </div>
  );
}
