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
  - ✅ **4A Onboarding backend:** `onboarding_progress` / `onboarding_steps`, draft autosave, complete (upserts real records) and skip, resume (`current_step`), `action_required` when a finished step stops being valid, launch (`tenant.status → active`), and the post-launch checklist built from real records. `PATCH /tenant` for profile, modules and preferences. In the OpenAPI contract; integration-tested.
  - ✅ **4B Team backend:** invitations (create, resend with token rotation, revoke, 7-day expiry, 60 s resend cooldown, at most 5 sends), invitee preview / accept as a new user / join as a signed-in user (email must match; a removed member is reactivated), member access changes, suspend/reactivate/remove, custom roles (create, edit, delete when unused).
    - No privilege escalation: nobody grants a permission or branch they lack; only owners hand out the owner role; the account owner and the last owner are protected.
    - Every membership change bumps `perms_version`, so old tokens get `TOKEN_STALE`. Invitation tokens travel in request bodies, never URLs. Integration-tested (`TestTeam`, 10 cases).
  - ✅ **4C Wizard UI:** 8 steps (business profile, entities & tax, branches, modules, products, customers, team, preferences) + review and launch, 2 s draft autosave with flush on leave, resume where the server says, `action_required` fixes.
    - While a business is being set up, managers are sent from the dashboard to the wizard (other pages stay reachable under a "Continue setup" banner) and everyone else sees "setup in progress". Workspaces follow `enabled_modules` from `/me/permissions`.
  - ✅ **4D Team UI:** Settings → Team (members with roles and branches, edit access, suspend/reactivate, remove, removed-members view; invitations with resend and cancel; invite form) and roles management (create, edit, delete with the reason when blocked). Roles and permissions the user can't grant are shown disabled with the reason.
    - `/invite/:token` handles new accounts, existing accounts (sign in and come back) and signed-in users (wrong account → sign out on the spot).
    - Fix: the query cache is now cleared only on a real sign-out, not when the app starts signed out (that was dropping the invitation request).
  - ✅ **4E Welcome, tours, checklist:** a welcome card on each workspace's first visit (per user and business) offers a guided tour.
    - Tours use AntD `Tour` pointed at `data-tour` anchors in the shell, leaving out steps about features the role can't use and anchors not on screen. Reaching the last step records `completed`; closing early or "Not now" records `dismissed` (`user_tours`, `GET /me/tours`, `PUT /me/tours/{tour_key}`). "Take a tour" in the account menu replays it.
    - The setup checklist card on the management dashboard (owners/admins, after launch) links to each open task and can be hidden.
  - **Tests:** 117 web tests (wizard 8, team 6, invitation page 4, tours and checklist 6, plus earlier phases); Go integration suite green, including `TestTeam`, `TestTours` and the onboarding tests.
  - **Not yet / deferred:** direct member creation without email (needs username sign-in); printing and notification wizard steps (those modules don't exist yet); a server-side `ONBOARDING_INCOMPLETE` gate (gating is in the web app); role tours for POS, orders, deliveries and stock (they come with those modules); a browser E2E run of the exit scenario (covered today by API integration tests plus page tests).

*Phases 4 and 5 can run in parallel after Phase 3.*

## Phase 5 — Inventory, Billing Core & Retail POS
- Inventory: balances, movements, `inventory.Post`, opening stock, adjustments, branch stock transfers, requests, damage, production, reservations, negative-stock policy, low-stock alerts.
- Billing core: financial years (default FY), number series allocation, invoice posting (from retail sale), payment modes, payment recording, AR ledger (`receivables.Post`), on-account sales with credit-limit checks.
- POS: sessions (open/close cash), product grid, search, barcode, shortcuts, cart, discounts, split payments, idempotent checkout, receipt (58/80mm/A4 print CSS), history, reprint, void/refund (permission + audit), counter board.
- Offline handling per C4: cached catalogue (IndexedDB via TanStack Query persister), offline screen, safe retry of pending checkout using its idempotency key.
- **Exit:** concurrency test: 50 parallel checkouts on same SKU → balances = sum of movements; 100 parallel finalisations → numbers sequential with no gaps (R2); double-submit creates one sale; reservation invariants hold (R1).
  - ✅ **5A Inventory backend:** `stock_balances` (on hand, reserved, reorder level), the append-only `stock_movements` ledger (each with its balance after), and stock documents: opening stock, adjustment, damage, production, transfer (dispatch → in transit → receive) and request (submit → fulfil as an editable transfer draft, reject with a reason, or cancel). `inventory.Post` is the only way stock changes; it locks balance rows in a fixed order, so concurrent postings can't deadlock or lose updates.
    - **Numbering:** new `internal/numbering` package, shared with invoices in 5B. Numbers are gap-free per business entity, document kind and financial year (`ST2627-00001`; invoice numbers stay within GST's 16 characters). Financial years are created on first use from `fy_start_month`, and closed years refuse new numbers. Drafts have only a `draft_ref`; a refused posting rolls back its number.
    - **Negative stock (A2):** tenant setting `negative_stock_policy` (default `warn`) with an optional per-branch override. `block` → `INSUFFICIENT_STOCK`; `warn` → `NEGATIVE_STOCK_WARNING` with the affected lines until the user confirms (`allow_negative`).
    - **Rules:** opening stock only for items with no history in the branch; adjustments and damage need a reason; production needs an output line; quantities respect the unit's decimals; only stock-tracked, active items. Low stock = available ≤ reorder level (`GET /inventory/stock?low_stock=true`).
    - **Permissions:** `inventory.stock.view`, `inventory.document.manage`, `inventory.document.post`, `inventory.transfer.receive` and `inventory.reorder.manage`, all branch-scoped. Receiving needs the destination branch, and answering a request needs the supplying branch. Posting, dispatch, receipt and request decisions are audited.
    - **Database guards:** the app role can't update or delete movements, and a trigger refuses deleting any non-draft stock document.
    - **Tests:** `TestInventoryDocuments`, `TestInventoryBranchScopeAndIsolation` and `TestInventoryConcurrency`. In the concurrency test, 50 parallel damage postings against 10 units under `block` give exactly 10 successes, stock 0 and consecutive numbers; 40 parallel mixed adjustments give the exact expected balance; and every balance equals the sum of its movements.
    - **Moved to Phase 6:** stock reservations (R1). They hang off order lines, so they arrive with orders, where their invariants can be tested end to end. Until then `reserved` is 0 and `available = on_hand`. Low-stock **notifications** wait for the notifications module; the low-stock list exists now.
  - ✅ **5B Billing core backend:** retail checkout, invoices, payments and the customer receivables ledger.
    - **Checkout** (`POST /pos/checkout`, idempotent): one transaction issues a **finalised** tax invoice, or a bill of supply for composition entities (A3/A10). It is numbered gap-free from the entity's series (`INV2627-00001`, `BOS…`; ≤ 16 characters). The same transaction takes the stock out of the branch with `sale` movements under the negative-stock policy (C2/A2), records split payments (cash can carry a tendered amount, so change is kept), and posts the invoice and payments to the customer's account. `POST /pos/quote` returns the same figures without saving anything. `expected_total` guards against prices changing between display and payment (`PRICE_CHANGED`).
    - **Snapshots:** prices are resolved (R4) and tax decided (R6/R7) inside the checkout transaction (`pricing.ResolveTx`, `taxes.PrepareTx`). Each invoice line stores its price source, tax class, rates and CGST/SGST/IGST/cess amounts; the invoice stores the supplier, place of supply, rule version and rows, and the tax facts. Nothing is recomputed later.
    - **Money (A9):** new tenant settings `pricing_tax_mode` (`inclusive`, the default, means shelf prices include tax; `exclusive` adds tax on top) and `round_off_step` (0.05 / 0.50 / 1.00, default 1.00, or null for no rounding). Line tax is rounded per component, half-up. A tax-inclusive price is split so that taxable value + tax equals the shelf price wherever any 2-decimal split can (`gst.InclusiveTaxable`, unit-tested over thousands of prices).
    - **Payment modes:** seeded for every business (Cash, UPI, Card, Bank transfer, Cheque); they can be added, renamed and switched off, never deleted.
    - **Receivables (C1):** append-only `ledger_entries` plus a `customer_balances` cache updated in the same transaction (invariant tested). Outstanding = the customer's opening balance + ledger, and the opening balance locks once the account has entries (`OPENING_BALANCE_LOCKED`). `GET /customers/{id}/account` returns balance, credit and open/overdue invoices; `GET /customers/{id}/ledger` returns the statement with running balances.
    - **On account and credit (A6):** an unpaid remainder needs an approved customer. The customer's own limit and the group's limit (the sum over its outlets) are both checked under a lock (group row, then customer), so parallel sales can't overshoot. Going past a limit needs `billing.credit.override` and is audited. The due date comes from the customer's credit days, else the group's.
    - **Receipts** (`POST /payments`, idempotent): numbered `RCT…` per entity, credited to the account, and applied to the customer's finalised invoices of the same entity (at most the amount due). The rest stays on account as an advance.
    - **Permissions:** `pos.sale.create`, `billing.invoice.view`, `billing.payment.view`, `billing.payment.record` and `billing.credit.override` (branch-scoped), plus `billing.payment_mode.manage` and `receivables.ledger.view`. Admin and manager get all; accountants get the billing and ledger keys except selling and override; cashiers can sell and view invoices and payments; salespeople can view invoices and ledgers.
    - **Database guards:** the app role has no DELETE on invoices or payments, and can't change invoice lines, allocations or ledger entries.
    - **Tests:** `TestBillingCheckout` covers tax-inclusive splitting and round-off, split payment with change, replay, refusals, bill of supply, credit limit and override, group limit, receipts and statement, exclusive pricing, branch scope and tenant isolation. In `TestBillingConcurrency`, 100 parallel checkouts against 60 in stock under `block` give exactly 60 sales numbered 1–60 with no gaps and stock 0; 10 parallel submits with one key store one sale; and 10 parallel on-account sales against a ₹1,000 limit give exactly 3. Unit tests cover round-off and payment status.
    - **Done in 5C:** POS sessions, discounts and overrides, sales history, returns via credit notes and the counter board. Bulk invoices, drafts, discard and cancel, allocating advances later, cancelling payments and refunds come in Phase 7, as planned. Retail sales are invoices without an order for now; the retail order record joins with orders in Phase 6.

  - ✅ **5C POS backend:** till sessions, line discounts and price overrides, sales history, returns and the counter board.
    - **Till sessions:** a cashier opens a session at a branch with an opening float (`POST /pos/sessions`); checkout and cash refunds need one (`POS_SESSION_REQUIRED`). Closing records counted cash against expected cash (float + cash taken − cash refunded) and the difference. The session summary shows sales, discounts, on-account sales, credit notes, and takings and refunds by mode. Cashiers see and close their own sessions; `pos.session.manage` covers everyone's in a branch. A close waits for sales in flight, so nothing lands in a closed session.
    - **Discounts and overrides:** a line can take an amount or a percentage off (`pos.discount.apply`) and a manual price (`pos.price.override`, sensitive, audited; the line's price source becomes `manual`). Tax is computed on the discounted value, and the invoice stores `discount_total`.
    - **Sales history:** `GET /invoices?created_by=me` and `?pos_session_id=`.
    - **Returns (R3):** a retail sale is corrected only with a credit note (`POST /invoices/{id}/credit-notes`, idempotent, `billing.credit_note.create`). It is numbered `CN…` per entity. Tax is reversed in proportion to the returned quantity, and the final return of a line takes exactly what is left, so credit notes never exceed the invoice. The credit first settles what is still due on the invoice, then is refunded; a customer may keep the rest on account, while a walk-in must be refunded in full (`REFUND_REQUIRED`). Restocked lines come back as `sale_return` movements, and `restock: false` writes the goods off. Ledger: the credit note is a credit, each refund a debit.
    - **Counter board:** a sale sent to the counter starts as `preparing`, then moves forward only to `ready` and `handed_over` (`GET /pos/counter-board`, `POST /invoices/{id}/counter-status`).
    - **Permissions:** `pos.session.manage`, `pos.discount.apply`, `pos.price.override` and `billing.credit_note.create`, all branch-scoped. Admin and manager get all four; accountants get session management and credit notes; cashiers can give discounts.
    - **Database guards:** no update or delete on credit notes or refunds, no update on credit note lines, and no delete on sessions; only `returned_qty` of an invoice line may change.
    - **Tests:** `TestPOSSessionsDiscountsReturns` covers sessions, discounts and overrides, my sales, walk-in and customer returns, cash refunds without a session, the counter board, and session close with reconciliation. Six parallel returns of one line that has room for three give exactly three credit notes. A unit test covers the proportional share.
    - **Not yet:** receipt printing and offline selling are web work (5D–5F); bill-level discounts and discount caps per role are not built.

  - ✅ **5D Inventory screens (web):** Inventory menu in all three workspaces, shown to holders of `inventory.stock.view`.
    - **Stock:** per branch (defaults to your first branch, kept in the URL), with search, category, low-stock and in-stock filters. Quantities show in the item's unit and never round; below-zero and low-stock items are tagged. Holders of `inventory.reorder.manage` set or clear a reorder level inline. Each item links to its movements and opens its stock in every branch you can see.
    - **Movements:** the stock ledger per branch, filtered by item, movement type and dates, each linked to its document.
    - **Stock documents:** a list with type, status and branch filters, and a "New document" menu that explains each type. The draft form covers every type: two branches for transfers and requests, in/out per line for adjustments and production, a reason where posting needs one, and quantities checked against the unit's decimals. Server field errors land on the right line.
    - **Actions** follow the document's state and the permission in the right branch: post, dispatch, send a request, receive, send stock for a request (opens the transfer draft), decline with a reason, withdraw, and delete a draft. Each asks for confirmation in plain words. A below-zero warning lists the short items and offers "Post anyway"; refused postings list what is missing; existing opening stock names the SKUs.
    - **Backend:** `GET /me/branches` (any member; `?all=true` adds every active branch with `accessible: false` so a branch-limited manager can name a transfer's destination). Test `TestMyBranches` covers scoping and tenant isolation.
    - **Tests:** unit tests for actions per state and quantity checks; page tests for the stock list and reorder level, creating a damage draft, the below-zero confirmation, branch-scoped request buttons, and answering a request.

  - ✅ **5E Retail till (web):** a Till menu in the retail workspace (till, sales, counter board).
    - **Till session:** the till remembers its branch on the device and opens only in branches where you can sell. With no open session, you count the float and open the till. "Close till" shows the session summary (sales, discounts, returns, takings and refunds by mode, expected cash), takes the counted cash, and reports the drawer as matching, short or over.
    - **Selling:** scan or search (F2). An exact barcode or SKU adds the item at once, and scanning again adds one more; products with variants ask which one. The cart edits quantities within the unit's decimals, and line discounts (% or amount) and price changes appear only with `pos.discount.apply` / `pos.price.override`. Prices, tax and totals come from `/pos/quote`; nothing is worked out in the browser. Pay (F9) is enabled only once the quote matches the cart as it is now. Customer search (or a walk-in name and phone).
    - **Payment:** split across modes with a "rest" button per mode; cash can exceed the total and the change is shown and recorded as tendered; non-cash refs; the remainder goes on account only for an approved customer; optional send to the counter board and a note. Checkout sends `expected_total`, so changed prices come back as `PRICE_CHANGED` and refresh the cart. A below-zero warning asks "Sell anyway"; a credit limit asks for an override only from holders of `billing.credit.override`; both re-send with a new idempotency key.
    - **Offline (C4):** each sale is saved on the device with its idempotency key before it is sent. If the server can't be reached, the cashier is told not to ring it up again, and the sale is resent with the same key (on reconnect or "Send now"), so it is recorded once. Sales the server refuses can be discarded. A cached catalogue for selling fully offline is not built.
    - **Receipt:** tax invoice or bill of supply with GSTIN, lines, discounts, CGST/SGST/IGST/cess, round-off, payments with change, amount on account and the declaration. Print CSS for 58 mm, 80 mm and A4, chosen per device; only the receipt prints.
    - **Sales:** my sales or all sales I can see, with payment-status filter and search; open a sale to reprint it or take items back. Returns pick quantities per line (at most what is left), restock or write off, a reason, and pay back by any mode, or keep the credit on a customer's account. The result shows what settled the bill, what to pay back and what stays on account.
    - **Counter board:** preparing and ready columns per branch, oldest first, refreshing every 10 seconds.
    - **Backend:** `refund_rest_to` (and `refund_reference`) on `POST /invoices/{id}/credit-notes` pays back exactly what is due, so the till doesn't compute it; tested in `TestPOSSessionsDiscountsReturns`.
    - **Tests:** exact decimal arithmetic (BigInt), the cart, payment settlement with change and splits; page tests for opening the till, a barcode sale with change and receipt, the offline resend with one key, the below-zero confirmation with a new key, a walk-in return, and the counter board.

  - ✅ **5F Billing screens (web):** a Billing menu in management (invoices, payments, credit notes, till sessions, payment modes) and in the bulk workspace (the first three). No backend changes.
    - **Invoices:** one list for till and bulk sales, with search and filters for branch, payment status, channel, dates and "overdue only"; links from a customer or a till session arrive filtered. Past-due invoices are marked. The invoice page shows the parties, place of supply, tax rule version, lines with returned quantities, the tax split, paid, credited and due amounts, payments and credit notes, each linked. From it you can print on 58 mm, 80 mm or A4, take items back (same return flow as the till), or record a payment.
    - **Record payment:** customer, branch, mode, amount, date (not in the future), reference and notes. The customer's unpaid invoices are listed oldest first, with an amount per invoice and an "Apply oldest first" button; whatever isn't applied is shown as the advance kept on account. Applying more than was received is refused before sending. Server errors for one invoice show on that row. The idempotency key follows the request body: the same receipt sent again (double click, dropped connection) reuses the key, so it is recorded once, and a corrected receipt gets a new key. Arriving from an invoice, its amount due is filled in and applied to it.
    - **Payments:** list with branch, mode (inactive modes included), type (till sale or receipt), dates and "with advance left" filters. The payment page shows the invoices it paid and any advance left.
    - **Credit notes:** list with branch and dates; the page shows items returned (restocked or not), the tax split, and how the amount was settled: taken off the invoice, refunded by mode, or kept on account.
    - **Till sessions:** every opening and closing with expected cash, the count, and short, over or exact. A session opens in a drawer with its summary, closing note and a link to its sales. The menu item shows for `pos.session.manage`; the server lists your own sessions plus those in branches you manage.
    - **Payment modes:** all modes including inactive ones; holders of `billing.payment_mode.manage` add or edit name, type, order and active. Modes are never deleted.
    - **Customer account:** on the customer page for holders of `receivables.ledger.view`: outstanding (or advance held), available credit, open and overdue invoices (each linking to the filtered invoice list), credit terms, the group's balance, and "Record payment". The statement covers a chosen period (last three months by default), with opening balance, a running balance per entry, debit and credit totals, and closing balance. Invoices, payments and credit notes link to their pages.
    - **Tests:** unit tests for oldest-first allocation, the allocated total, overdue and customer labels. Page tests cover: the invoice list with the overdue filter and invoice page; a receipt prefilled from an invoice, applied oldest first, refused per row by the server, corrected (new key), unreachable and resent (same key); refusing to over-apply; till sessions with a short count; payment modes, including inactive ones and adding one; and the customer account with statement links.

## Phase 6 — Bulk Orders & Fulfilment
- Order types with stock-deduction points (C2), order create/edit, state machine, reservations, board + list dashboard, filters, late flags, bulk actions, export.
- Quotations + conversion.
- Order transfers (request/accept/reject, locking, history, notifications via outbox).
- Delivery: drivers, runs, daily sheet, My Deliveries (mobile), proof upload, COD, returns/damage movements.
- Reservation expiry job (R1); early invoicing locks transfer eligibility (R3); supply status tracking; invoice finalised at the legal issuance point inside the dispatch/handover transition (R9).
- **Exit:** each order type deducts stock exactly at its configured point (tests); concurrent transfer requests → exactly one succeeds; acceptance moves reservations atomically (R5); invoiced orders can't be transferred; driver sees only own stops.
  - ✅ **6A Orders core (backend):** bulk order types, draft/confirmed orders, price snapshots (R4), status lifecycle and soft stock reservations (A1, R1). Retail sales stay invoices issued at checkout (5B); orders cover the bulk channel only.
    - **Order types (C2, R9):** seeded per business via `seed_order_types(tenant)` (`dc`, `cod`, `pickup`, `walkin`); custom types can be added and updated (`GET|POST /order-types`, `PATCH /order-types/{id}`, `orders.type.manage`). `invoice_issuance_point` is enforced as no later than the legal point for `stock_deduction_point`.
    - **Orders & pricing (R4):** `POST /orders/quote` and draft CRUD (`GET|POST /orders`, `GET|PATCH|DELETE /orders/{id}`; A19 hard-delete for drafts only). Priced through `billing.PriceCartTx` (`channel = "bulk"`). Discounts need `orders.discount.apply`; manual prices need `orders.price.override`. Drafts re-price non-manual lines on save; confirmed/open orders (before dispatch/invoicing, else `ORDER_LOCKED`) keep stored line prices (R4) and re-sync reservations.
    - **Confirmation, credit & lifecycle:** `POST /orders/{id}/confirm` checks `expected_total` (`PRICE_CHANGED`), approved customer (`CUSTOMER_NOT_APPROVED`), and customer + group credit limits including other open uninvoiced orders (A6; `override_credit_limit` needs `billing.credit.override`), allocates gap-free `ORD` numbers, and reserves stock. `start`, `ready`, and `cancel` (`orders.order.cancel`, reason required, releases reservations) record `order_status_history` and audit logs.
    - **Reservations & expiry (A1, R1):** one active `stock_reservations` row per `(order_item_id, branch_id)`, synced under balance row locks. `tenant_settings` adds `reservation_enforcement` (off by default, overridable per branch), `reservation_grace_hours` (24), and `reservation_fallback_hours` (72); enforced branches fail outgoing movements (POS checkout and stock documents) with `409 INSUFFICIENT_AVAILABLE_STOCK`. Worker runs `orders:reservation_expiry` every 5 minutes via `expire_stock_reservations(1000)` on `nexus_platform` (`FOR UPDATE SKIP LOCKED`, explicit RLS policies for `nexus_platform` because of `FORCE ROW LEVEL SECURITY`), releasing only the reservation and writing a system audit row.
    - **Tests:** `TestOrders`, `TestOrderReservationExpiry`, and `TestOrderConfirmConcurrency` integration tests cover order types, draft/confirm/edit/cancel lifecycle, permissions, credit holds across open orders, reservation enforcement at the till, expiry idempotency, and concurrent confirmations. In the OpenAPI contract.
    - **Next in Phase 6:** quotations (6B), branch order transfers (6C), dispatch/handover/invoicing (6D), delivery runs/COD/returns (6E), and web screens (6F+).
  - ✅ **6B Quotations (backend):** bulk quotations (`quotations`, `quotation_items`, `quotation_status_history`), gap-free `QT` numbering on send/approve, validity expiry, and conversion to draft orders with R4 price snapshots.
    - **Lifecycle & rules:** `draft` (editable, hard-deletable A19, `valid_until` defaults to +14 days) → `sent` (allocates `QT` number, checks optional `expected_total`) → `approved` or `rejected` (reason required) → `converted` (creates a draft bulk order with `orders.quotation_id` keeping every quoted line's price snapshot verbatim through confirmation, R4). Deleting a converted draft order reverts the quotation back to `approved` (or `expired` if lapsed).
    - **Expiry:** `expires_at` stores the end of `valid_until` in the branch's timezone; `Approve` and `Convert` enforce validity in real time (`409 QUOTATION_EXPIRED`), and the worker runs `quotations:expiry` every 15 minutes (`expire_quotations(1000)` on `nexus_platform` with `SKIP LOCKED`, status history, and system audit row).
    - **Permissions:** `orders.quotation.view`, `orders.quotation.manage`, `orders.quotation.approve` (branch-scoped; salesperson gets view+manage, admin/manager get all, accountant gets view). Discounts and price overrides reuse `orders.discount.apply` and `orders.price.override`.
    - **Tests:** `TestQuotations` and `TestQuotationExpiry` integration tests cover quoting, drafts, permissions, send/reject/approve/convert, R4 price preservation after price changes and order confirmation, draft-order deletion revert, branch scope, tenant isolation, real-time expiry refusal, and idempotent worker expiry. In the OpenAPI contract.
    - **Next in Phase 6:** branch order transfers (6C), dispatch/handover/invoicing (6D), delivery runs/COD/returns (6E), and web screens (6F+).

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
