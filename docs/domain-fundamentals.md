# PayGuard — Financial Domain Fundamentals

## Overview

PayGuard is a financial transaction auditing and risk detection platform built for accounts payable and financial operations teams. It uses synthetic transaction data for educational purposes—it does not process real money, connect to real bank accounts, or automatically classify suspicious transactions as confirmed fraud.

For Day 1, PayGuard supports **Indian Rupees (INR)** only, with all monetary amounts represented as **integer minor units (paise)** (where `1 INR = 100 paise`).

---

## Core Financial Concepts

### 1. Vendor
A **vendor** (or supplier) is an external business or individual that provides goods or services to an organization in exchange for payment.
- **Example:** *Acme Cloud Services Pvt. Ltd.* (`VND-1042`) supplies cloud hosting to a company and bills them monthly.

### 2. Invoice
An **invoice** is a formal commercial document issued by a vendor requesting payment for goods delivered or services rendered. It typically specifies the vendor, invoice date, line items, taxes, and total amount due.
- **Example:** Acme Cloud Services issues an invoice dated 01 Dec 2026 for ₹25,000.00 for November hosting usage.

### 3. Invoice Reference
An **invoice reference** (or invoice number) is the alphanumeric identifier assigned by the vendor to uniquely identify a specific invoice.
- **Example:** `INV-2026-0084`. In real-world systems, the same invoice reference may be entered with inconsistent formatting, such as `inv 2026 0084`, `INV/2026/0084`, or `INV-2026-084`.

### 4. Financial Transaction
A **financial transaction** in PayGuard's context is an imported record representing a payment instruction, disbursement, or payout recorded in the organization's payment export.
- **Example:** A record showing that ₹25,000.00 (`2500000` paise) was paid to `VND-1042` against `INV-2026-0084` on `2026-12-03T10:15:00+05:30`.

### 5. Payment Reference
A **payment reference** (such as a UTR, NEFT/RTGS/IMPS reference, or internal ERP payment voucher ID) identifies the payment execution itself rather than the vendor's invoice.
- **Example:** `TXN-9981204` or bank reference `UTR2633800192`. One invoice could inadvertently have two separate payment references if paid twice.

### 6. Accounts Payable (AP)
**Accounts Payable (AP)** is the business function (and accounting liability) responsible for verifying vendor invoices, approving disbursements, and ensuring suppliers are paid accurately and on time—without paying the same obligation twice.

### 7. Duplicate Invoice
A **duplicate invoice** occurs when the same invoice is submitted or entered into the AP system more than once—either intentionally, due to vendor re-submission, or due to manual data-entry mistakes.
- **Example:** A vendor emails `INV-2026-0084` twice, and two different AP clerks enter it on different days.

### 8. Duplicate Payment
A **duplicate payment** occurs when an organization pays a vendor more than once for the same underlying obligation (the same invoice or goods/services).
- **Example:** Paying ₹25,000.00 (`2500000` paise) to `VND-1042` against `INV-2026-0084` on Monday via `TXN-1001`, and paying ₹25,000.00 again on Wednesday via `TXN-1009` for the exact same `INV-2026-0084`.

### 9. Near-Duplicate Payment
A **near-duplicate payment** is a payment that does not match an earlier transaction character-for-character, yet closely resembles it in vendor, amount, timing, and invoice reference (often due to typos, formatting differences, or prefix/suffix variations).
- **Example:** Paying ₹18,500.00 (`1850000` paise) to `VND-2010` for `INV-8841`, followed shortly by another ₹18,500.00 payment to `VND-2010` for `INV-884I` (letter `I` instead of digit `1`) or `INV/8841`.

### 10. Transaction Anomaly
A **transaction anomaly** is a payment pattern that deviates from expected norms or configured business rules—even if it is not a direct invoice duplicate.
- **Example:** A vendor whose typical monthly invoice is ₹15,000–₹20,000 suddenly receives a payment of ₹4,50,000 (`45000000` paise), or receives three identical-amount payments within 10 minutes.

### 11. Financial Auditing
**Financial auditing** is the systematic inspection and verification of financial records, transactions, and internal controls to ensure accuracy, detect errors or irregularities, and maintain accountability.

### 12. Financial Risk Exposure
**Financial risk exposure** is the total monetary value potentially at risk of loss due to duplicate payments, overpayments, or unverified anomalous transactions.
- **Example:** If 4 flagged pending alerts represent potential duplicate payments of ₹25,000, ₹18,500, ₹12,000, and ₹40,000, the gross potential exposure awaiting review is ₹95,500 (`9550000` paise).

### 13. False Positive
A **false positive** occurs when PayGuard flags a legitimate, valid payment as suspicious.
- **Example:** A company has two valid monthly retainer contracts with a consultant, both for ₹50,000 (`5000000` paise) in the same week under different POs, and a rule flags the second payment as a potential anomaly.

### 14. False Negative
A **false negative** occurs when an actual duplicate payment or genuine anomaly slips past the detection engine without generating an alert.
- **Example:** A duplicate payment is entered with a completely altered invoice reference (`MISC-OCT` vs `INV-902`) and a slightly modified amount due to a ₹1 rounding fee, evading both exact and fuzzy rules.

### 15. Manual Exception Review
**Manual exception review** is the human-in-the-loop workflow in which an AP analyst or auditor inspects flagged alerts, verifies underlying invoices or ERP records, and marks each alert as **confirmed** (genuine issue) or **dismissed** (false positive / legitimate payment).

### 16. Idempotency
**Idempotency** means performing the same operation multiple times produces the same system state as performing it once, without creating unintended duplicate side effects.
- **Example:** Uploading the exact same CSV export file (`march_payments.csv`) twice should not import the same file twice or multiply existing transaction rows.

### 17. Audit Trail
An **audit trail** is a chronological, append-oriented log recording who performed what action on which entity and when, along with supporting context.
- **Example:** Recording that `analyst_a` changed Alert `#42` from `pending` to `dismissed` at `2026-12-09T14:22:10Z` with the note `"Verified separate monthly retainer invoice"`.

---

## Critical Financial & System Distinctions

### 1. Duplicate Transaction Records vs. Actual Duplicate Payments
- **Duplicate Transaction Record (Technical/Ingestion Duplicate):** The exact same payment event (same `external_transaction_id` or exact same CSV file) is imported into PayGuard twice because of a retry or re-upload. This is a data-pipeline issue and should be prevented or rejected during ingestion.
- **Actual Duplicate Payment (Business Duplicate):** Two **distinct** payment events (`TXN-1001` and `TXN-1009`) actually occurred in the payment ledger against the same vendor and invoice. PayGuard **must store both rows** so the detection engine can flag the business-level duplicate.

### 2. Duplicate Payments vs. Legitimate Recurring Payments
- **Duplicate Payment:** Two payments settling the **same** obligation (same invoice or identical work).
- **Legitimate Recurring Payment:** Periodic payments of the same amount to the same vendor for **different** billing cycles (e.g., ₹30,000 rent every month: `RENT-OCT-2026`, `RENT-NOV-2026`, `RENT-DEC-2026`). Good detection rules combine amount, vendor, invoice reference, and time window—and rely on manual review to avoid misclassifying legitimate retainers.

### 3. Suspicious Transactions vs. Confirmed Fraud
- A **suspicious transaction** is simply a statistical, structural, or rule-based candidate that warrants attention (often caused by human error, ERP glitches, or vendor re-billing).
- **Confirmed fraud** implies intentional deception proved through investigation. PayGuard **never** labels a transaction as "fraud" automatically; it assigns an explainable risk score and places alerts in a `pending` state for human verification.

### 4. Invoice Identifiers vs. Payment Identifiers
- **Invoice Identifier (`invoice_reference`):** Assigned by the **seller/vendor** to describe what is owed (e.g., `INV-2026-0084`).
- **Payment Identifier (`external_transaction_id` / payment reference):** Assigned by the **buyer's ERP or bank** to identify a specific money transfer (e.g., `PAY-77312`).
- Two transactions with **different** payment identifiers and the **same** invoice identifier are the classic signature of a duplicate payment.

### 5. Exact Matching vs. Fuzzy Matching
- **Exact Matching:** Normalizes text (e.g., uppercasing, trimming, stripping punctuation) and checks for an exact canonical match via hashing or equality on `(vendor_id, normalized_invoice_reference, currency, amount_minor)`. Fast ($O(1)$ hash lookup) and high precision.
- **Fuzzy Matching:** Measures string similarity (such as Levenshtein edit distance) between normalized invoice references within candidate groups (same vendor, currency, amount, and time window) to catch typos like `INV-1042` vs `INV-104Z` or `INV-0084` vs `INV-084`.

---

## Why Financial Amounts Must Not Use Floating-Point Numbers

Monetary values must **never** be stored or calculated using binary floating-point types (`float32`, `float64`, IEEE 754 `DOUBLE PRECISION`, `REAL`).

### The Representation Problem
Binary floating-point numbers represent fractions in base 2. Many base-10 decimals cannot be represented exactly in binary:
- In IEEE 754 floating-point arithmetic, `0.1 + 0.2` evaluates to `0.30000000000000004`.
- In INR, `₹199.99 + ₹0.01` or summing thousands of tax/invoice amounts can accumulate rounding drift.
- Equality checks—essential for exact duplicate detection (`amount_a == amount_b`)—become unreliable if one system stores `25000.10` as `25000.099999999999` and another stores `25000.1`.

### PayGuard's Approach: Integer Minor Units (Paise)
- PayGuard initially supports **INR only**.
- Every monetary value is stored as a signed 64-bit integer (`BIGINT` in PostgreSQL, `int64` in Go) representing **paise** (`amount_minor`).
- Examples:
  - `₹1.00` → `100` paise
  - `₹25,000.50` → `2500050` paise
  - `₹1,25,000.00` → `12500000` paise
- Integer comparisons (`amount_a == amount_b`), sums, and indexing are exact, deterministic, and immune to IEEE 754 representation errors.

---

## Scope & Disclaimer on Risk Detection

PayGuard is a **decision-support and risk-detection tool** operating on synthetic data:
- It surfaces **potential financial risks** (exact duplicates, near-duplicates, and rule-based anomalies) with human-readable reasons.
- It **does not guarantee** the detection of all duplicate payments or fraud (false negatives are always possible if data is missing or deliberately obfuscated).
- All flagged findings require **manual review** by a qualified analyst or auditor before taking financial or disciplinary action.
