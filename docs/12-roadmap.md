# 12 — Implementation Roadmap

Each phase ends with a demo, green CI, updated docs and a short "done / remaining / blockers" summary. A phase is not done until its exit criteria are met (Definition of Done from PRD §31.I).

> **Change vs. initial plan:** retail checkout issues a tax invoice and records payment (A3), so a **billing core** (number series, invoice posting, payment recording, AR ledger) moves into Phase 5. Phase 7 adds the advanced billing features.

## Phase 0 — Design (this folder) ✅ pending approval
Exit: documents 00–14 approved; open decisions closed.

## Phase 1 — Foundation
- Monorepo: `server/` (Go), `web/` (Vite React TS), `deploy/` (compose, Dockerfiles), `docs/`, `.github/workflows/`.
- Go: config (env, validated), slog JSON, request ID, recover, CORS, health/ready, AppError + envelope, graceful shutdown, pgxpool, Redis client, migrations runner, tx manager skeleton, OTel bootstrap (no-op exporter locally).
- Migration 0001: extensions (`pgcrypto`, `citext`, `pg_trgm`), DB roles (`nexus_owner`, `nexus_app`, `nexus_platform`), `outbox_events`, `audit_logs`, `idempotency_keys`.
- Web: strict TS, ESLint (no `any`), design tokens + AntD theme (light/dark/system), app shell (header, collapsible sidebar, breadcrumbs, mobile drawer), router with workspaces in URL, error boundaries + all error pages, Axios client + error normaliser, offline detection banner.
- Docker Compose: postgres, redis, minio, mailpit, api, worker, scheduler, web.
- CI: Go vet/lint/test, web typecheck/lint/test/build, OpenAPI lint.
- **Exit:** `docker compose up` → shell renders with theme switch; `/readyz` green; CI green; error pages reachable.
- **Prerequisites on your machine:** Go 1.23+, Docker Desktop running.
- **Phase 1 status (2026-12-04):** built and verified locally, not yet run in CI. Deliberate changes vs. the plan above:
  - **Deferred to the phase that first uses them** (no idle services or unused dependencies): worker + scheduler binaries and Mailpit → Phase 2; object storage → Phase 3; OpenTelemetry exporter → Phase 11. Tracing context is not yet propagated.
  - **Integration tests** use the compose Postgres/Redis (CI: service containers) with a throwaway database per run, instead of testcontainers — far fewer dependencies.
  - **Docker images** (`server/Dockerfile`, `web/Dockerfile`) and the full `docker compose up` are verified only in CI, to save local disk space. Locally the API runs with `go run` against compose Postgres/Redis.
  - The tenant RLS helper `app_current_tenant()` exists; RLS policies arrive with the first tenant tables in Phase 2.

## Phase 2 — Identity, Tenancy, Access
- Migrations: users, pending_registrations, otp_codes, tenants, tenant_settings, business_entities, branches, memberships(+branches, roles), roles, permissions, role_permissions, sessions, refresh_tokens, number_series, RLS policies.
- Auth endpoints (register/verify/resend/login/refresh/logout/forgot/reset/switch-tenant), rate limits, lockout, email jobs via Asynq + Mailpit.
- Tenant/branch/permission middleware; permission catalogue + system role templates; `/me`, `/me/permissions`, sessions UI.
- Idempotency middleware, outbox relay, audit recorder.
- Web: login, register, OTP verify, forgot/reset, tenant switcher, guards, permission hook, sessions page.
- **Exit:** tenant-isolation suite passing (doc 13), refresh rotation reuse-detection test passing, E2E register→verify→login.
- **Phase 2 status (2026-12-05):** backend and web built and verified locally; not yet run in CI or with Docker images.
  - **Verified:**
    - Go unit tests and 16 integration tests: tenant isolation through the API and RLS, refresh reuse detection plus the race window, permissions, branch scope, `TOKEN_STALE`, lockout, per-IP rate limit, registration idempotency, password reset and change.
    - The flow register → verify → login → org setup → refresh/reuse → reset was run end to end with curl against the real API and worker.
    - Web typecheck, lint, tests and build.
  - **Changes vs. the plan above:**
    - Mailpit is replaced by the `log` mail driver (A11).
    - sqlc is dropped (doc 04).
    - Login lockout lives in Redis (doc 07).
    - Role templates live in code (doc 05).
    - The `REFRESH_RACE` grace window is added (doc 07).
    - `tenants` gains `state` and `city` from registration.
  - **Deferred:**
    - Outbox relay: Phase 2 emits no domain events, so the relay ships with the first producer.
    - Browser E2E automation (Playwright) is not set up yet. The E2E flow above was exercised through the API, and the web flows through component tests.
    - Docker image builds and `docker compose up` for the new worker/scheduler services are not verified locally (disk space); CI covers them.

## Phase 3 — Master Data & Data Tooling
- Tax engine interface + GST plugin; tax classes.
- Categories, brands, units, products + variants, images (S3 presigned).
- Customers, groups/outlets, contacts/addresses, approval workflow.
- Price lists, price groups, customer prices, `POST /pricing/resolve` with price source.
- Import pipeline (template, validate, preview, commit) for products, customers, prices; export jobs.
- `NxDataTable`, filter bar, URL sync, saved views, table preferences.
- **Exit:** CRUD + import for products/customers works E2E; price resolution tested for every precedence, same-scope overlap, cross-level overlap and tie-break case (R4); versioned GST engine (R7) with the R6 decision table as data rows (validation status per row, unresolved rows block finalisation) and scenario-pack tests incl. unregistered recipient, SEZ, bill-to-ship-to, composition → Bill of Supply and non-overridable composition blocks (R6).
- **Status (in progress):**
  - ✅ **3A Catalogue** (backend): categories (≤5 levels, no cycles), brands, units, tax classes with versioned rates (R7), products + variants, SKU/barcode lookup, cost price hidden without `products.cost.view`. Integration-tested; in the OpenAPI contract. Product images move to 3E with object storage.
  - ✅ **3B Customers** (backend): groups with a billing account and group credit terms (A6), customers with GST registration (GSTIN checksum, state derived), contacts, addresses, generated codes, approval workflow. Integration-tested; in the OpenAPI contract.
    - Approval: approvers' customers are approved at once; others start `pending`. Rejecting needs a reason; editing a rejected customer resubmits it. After approval, credit terms and opening balance change only with `customers.customer.approve`.
    - PATCH is partial (absent = unchanged, `null` = clear).
    - Opening balance is captured now and posted as a ledger entry in Phase 7 (C1).
    - Credit-limit enforcement and "pending customers can't be invoiced on credit" arrive with orders (Phase 6) and receivables (Phase 7).
  - ✅ **3C Pricing** (backend): price groups (customers assigned via `price_group_id`), customer-specific prices, price lists (channel, branches, priority, sequence, window, status), `POST /pricing/resolve` returning the R4 snapshot fields (`unit_price`, `unit_id`, `price_source`, `price_source_ref_id`, owner).
    - Tests cover every precedence level, same-scope overlap (rejected, with the conflicting row), cross-level overlap (allowed), adjacent windows, each list tie-break (priority → effective_from → sequence), branch and channel applicability, inactive/archived lists, walk-in sales, branch access and tenant isolation. A mutation check confirmed the tie-break tests fail when the ordering is reversed.
    - `pricing.override` (manual price override) arrives with orders, where it is used.
  - ✅ **3D Tax engine** (backend): versioned GST engine (R7). The R6 decision table is stored as data rows in `tax_rule_sets` / `tax_rule_rows`. It has rows T1–T6 for place of supply and S1–S3 for the supplier's regime, and each row carries its own validation status. The statutory blocks are in code and can't be overridden. `POST /tax/evaluate` and `GET /tax/rule-sets` are in the OpenAPI contract.
    - The supplier comes from branch → business entity, and the recipient from the customer record. Rates come from the tax class in effect on the supply date. Rounding follows A9.
    - The scenario pack has 26 cases: registered and unregistered recipients, bill-to-ship-to, SEZ, composition → Bill of Supply, both blocks, and the unresolved T6. It is mirrored by integration tests through the API.
    - Other tests: R7 (rate and rule set by date, none before 2017-07-01), tenant isolation, and the R8 production gate. A mutation check confirmed that the "database seed equals code" test fails when a seeded condition changes.
    - Practitioner documents: [gst-decision-table.md](compliance/gst-decision-table.md) and the generated [gst-scenarios.md](compliance/gst-scenarios.md). Both are **provisional**. The production gate refuses them until a GST practitioner signs off (R8, Phase 11).
    - Snapshotting onto orders and invoices, correcting supply facts, issuance timing, consolidation and cancellation scenarios arrive with the billing phases (5–7).
  - ✅ **3E Files, import/export** (backend): signed uploads and downloads, product images, and background import/export of products, customers and price-list prices through the worker. In the OpenAPI contract.
    - **Files:** upload-url → signed PUT (exact size and type) → confirm. Confirm checks the real content: images are decoded, limited to 8000 px a side and 40 MP, and re-encoded, which strips EXIF; import files must be CSV or XLSX (`.xls` refused). Links last 5 minutes. Import and export files are private to their creator. Storage uses the `local` driver (a compose volume); see [02 §7](02-system-architecture.md).
    - **Product images:** up to 10 per product, reorder, remove; the primary image comes with product lists and lookup. Images are not in the product detail or its audit snapshots, so signed URLs never reach the audit log.
    - **Import:** download a template (CSV/XLSX, with an instructions sheet) → upload → validate in the background (every row stored with its errors and intended create/update) → review rows → commit with `skip_duplicates` or `update_existing`. The whole file is refused for unknown, repeated or missing columns, or columns the user may not set (e.g. cost without `products.cost.view`). Limits: 10 MB, 10,000 rows. Commit re-checks each row, runs in batches of 200 and can resume; a row that fails is marked with its message and the rest still commit.
    - **Export:** CSV/XLSX with the template's columns, so a file can be edited and imported back. Cells starting with `=`, `+`, `-` or `@` are escaped against formula injection, and the escaping is undone on import.
    - **Tests:** unit tests for storage, signing (tampered, expired and wrong-operation tokens) and the spreadsheet code (including a workbook shaped like Excel's output); integration tests for uploads (wrong type or size, tampered links, a download link used to upload, private files, EXIF stripped), images, templates, all three import kinds in both modes, exports, permissions and tenant isolation; and one test through real Redis and Asynq, including a task that exhausts its retries. Mutation checks: skipping the image re-encode and ignoring `skip_duplicates` both made tests fail.
    - **Limits for now:** import creates simple products only (products with variants are created in the app and can be updated by SKU); customer addresses are set on create only; an empty cell keeps the existing value on update. Not built yet: the S3 driver and a sweep that deletes unconfirmed or orphaned files.
  - ✅ **3F Web screens:** screens for the catalogue, customers and import/export on top of a shared table kit. See [03 Tables](03-frontend-architecture.md#tables).
    - **Tables:** `NxDataTable` with server paging and sort, filters and search kept in the URL (deep links, refresh, back/forward), per-user column visibility and order, and saved views. Backend: `table_preferences` with `GET|PUT /me/tables/{table_key}` (validated, private per user and tenant), in the OpenAPI contract.
    - **Catalogue:** products list (image, filters by category/brand/tax class/status, archive scope) → create (simple or with variants) → detail with tabs for details, variants (add, edit, make default, archive) and images (upload, reorder, remove). Also categories (tree), brands, units, and tax classes with scheduled rates. A variant edit sends the full variant (the API replaces it), keeping attributes and a cost price the user can't see.
    - **Customers:** list → create (with an optional first contact and address) → detail with approval review, contacts, addresses and archive → edit (sends only the fields that changed). Customer groups. The GSTIN checksum is checked in the browser with the same algorithm as the server, and the state code is derived from it.
    - **Import/export:** new import (kind, price list, template download, file checks before upload) → detail that polls while checking, shows row errors, then commits with skip or update → result. Exports list with a fresh download link for each click.
    - **Shared:** server field errors are mapped onto fields, including list items (`variants[1].sku`, `contacts[0].email`). Money is formatted with BigInt and Indian grouping, never as floats. Every screen and action is gated by the same permission keys the API checks.
    - **Tests:** 87 web tests: unit tests for list state, column layout, category tree, GSTIN, money and form-error paths, plus page tests through the mocked API for products (URL → API parameters, saving a view, hiding a column, error with retry), customer create (server field errors on the customer and the contact, GSTIN check) and the whole import flow (upload, signed PUT, confirm, rows, commit in update mode, `.xls` refused). Go integration tests for table preferences.
    - **Not yet:** column resizing, bulk row actions and image cropping.
  - ✅ **3F.2 Pricing screens:** price lists, price groups, customer prices and a price check.
    - **Price lists:** listed in winning order, with a status that says whether the list applies today (applies, scheduled, ended, inactive, archived). The create/edit form covers channel, branches (empty = all), dates, priority, sequence (empty = next number) and active. The detail page searches items, adds or changes a price (replacing it if the item is already on the list), removes items and links to the import.
    - **Price groups:** list and detail with dated prices. Customer counts link to the customer list filtered by `price_group_id`, a new server filter (integration-tested, in the contract). Customers also get a "Price group" filter.
    - **Customer prices:** a "Special prices" card on the customer page.
    - **Dated prices (groups and customers share one component):** search, an "in force on" date filter, sort by price or start date, add, edit and delete, with "scheduled / in force / ended" tags. The API's end date is exclusive, so forms ask for the **last day** and convert (unit-tested, including leap years). A `PRICE_OVERLAP` conflict names the clashing range.
    - **Price check:** customer (or walk-in), branch, channel, date and up to 20 items → the price a sale would use, the standard price and where the price comes from (customer price, price group or price list, with a link).
    - **Shared:** `VariantPicker` (search products, then choose a variant when the product has variants) and branch selects that work without `org.branch.view` (all branches only, plus the record's current branches). `ArchiveToggle` moved to shared components. Pricing reaches the catalogue only through `modules/catalog/index.ts`, and customers reach pricing through `modules/pricing/index.ts`.
    - **Tests:** 93 web tests. New ones cover adding a group price through the picker and date picker (exact request body, last day → exclusive end, overlap message), creating a price list (exact body, duplicate sequence on its field), and the price check (request and source link).
    - **Not yet:** setting many prices in one screen (use import for now) and price history views.

## Phase 4 — Self-Onboarding & Team
- Onboarding progress/steps, draft autosave, complete/skip, resume, gating, checklist.
- 10-step wizard UI using Phase 2–3 services.
- Invitations (create/resend/revoke/accept new & existing user), direct member creation, member management, custom roles UI.
- Welcome screen; tour engine + first role tours.
- **Exit:** E2E: register → wizard (refresh mid-step, resume) → launch → invite → staff accepts → sees role tour and correct menus.

*Phases 4 and 5 can run in parallel after Phase 3.*

## Phase 5 — Inventory, Billing Core & Retail POS
- Inventory: balances, movements, `inventory.Post`, opening stock, adjustments, branch stock transfers, requests, damage, production, reservations, negative-stock policy, low-stock alerts.
- Billing core: financial years (default FY), number series allocation, invoice posting (from retail sale), payment modes, payment recording, AR ledger (`receivables.Post`), on-account sales with credit-limit checks.
- POS: sessions (open/close cash), product grid, search, barcode, shortcuts, cart, discounts, split payments, idempotent checkout, receipt (58/80mm/A4 print CSS), history, reprint, void/refund (permission + audit), counter board.
- Offline handling per C4: cached catalogue (IndexedDB via TanStack Query persister), offline screen, safe retry of pending checkout using its idempotency key.
- **Exit:** concurrency test: 50 parallel checkouts on same SKU → balances = sum of movements; 100 parallel finalisations → numbers sequential with no gaps (R2); double-submit creates one sale; reservation invariants hold (R1).

## Phase 6 — Bulk Orders & Fulfilment
- Order types with stock-deduction points (C2), order create/edit, state machine, reservations, board + list dashboard, filters, late flags, bulk actions, export.
- Quotations + conversion.
- Order transfers (request/accept/reject, locking, history, notifications via outbox).
- Delivery: drivers, runs, daily sheet, My Deliveries (mobile), proof upload, COD, returns/damage movements.
- Reservation expiry job (R1); early invoicing locks transfer eligibility (R3); supply status tracking; invoice finalised at the legal issuance point inside the dispatch/handover transition (R9).
- **Exit:** each order type deducts stock exactly at its configured point (tests); concurrent transfer requests → exactly one succeeds; acceptance moves reservations atomically (R5); invoiced orders can't be transferred; driver sees only own stops.

## Phase 7 — Advanced Billing & Receivables ⭐ MVP line
- Invoice from bulk orders (single + consolidated), drafts, finalise, cancel, due dates, PDF.
- Cancellation workflow by supply status with review path (R3), credit notes, payment allocation (partial, multi-invoice, unallocated credit), adjustments, refunds, reconciliation.
- Customer outstanding, ageing, statements; group balances.
- **Exit:** ledger invariants hold (balance = Σ ledger); allocation never exceeds invoice/payment; credit-limit enforcement tested. **A sweet shop / distributor can run daily operations.**

## Phase 8 — Real-time, Search, Printing
- Notifications: records, preferences, SSE (heartbeat, Last-Event-ID replay, Redis fan-out, dedupe), FCM devices + background/foreground handling + click routing, notification centre.
- Global search (Ctrl/Cmd+K) with recent searches.
- Print templates: designer settings, versions, duplicate, default, preview, server PDF (headless Chromium via a worker job).
- **Exit:** SSE replay test after forced disconnect; multi-instance fan-out test; FCM invalid token cleanup test.

## Phase 9 — Reports & Period Closing
- Report framework + all V1 reports, totals, Excel/PDF export jobs, print.
- Period locks, month/quarter close, FY close with carry-forward ledger entries, closing report, reopen with permission.
- **Exit:** report totals reconcile with source tables in tests; closing is idempotent; posting into locked period rejected.

## Phase 10 — Platform Admin & Experience
- Platform dashboard, tenant directory, suspend/resume, onboarding monitoring (stuck/inactive), support-access grants with audit.
- Menu customisation (drag, hide, reset per workspace), remaining role tours, saved filters polish.
- **Exit:** platform admin cannot read tenant business data without an approved grant (test).

## Phase 11 — Hardening & Release
- Security review against doc 14, dependency audit, pen-test style checks.
- Load test (k6) to NFR targets; query plan review; indexes.
- Accessibility audit (axe + keyboard pass).
- Full 20-workflow Playwright suite.
- Production deploy pipeline, monitoring dashboards + alerts, backup/restore drill (PITR).
- **GST practitioner review (mandatory release gate, R8):** tax calculations, place-of-supply rules, composition restrictions, bill-to-ship-to and SEZ scenarios, invoice / Bill of Supply / credit note formats, signed-off scenario pack in `docs/compliance/`.
- **Exit:** release checklist signed off **and** the R8 GST sign-off received. Until then NexusOS makes no GST-compliance claim and the tax engine is not released to production.
