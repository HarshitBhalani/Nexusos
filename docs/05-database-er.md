# 05 — Database ER Design

## Conventions
- PK `id UUID` (UUIDv7 generated in Go for index locality).
- Every tenant-owned table: `tenant_id UUID NOT NULL`, plus `UNIQUE (tenant_id, id)` so children can use **composite FKs** `(tenant_id, parent_id) → parent(tenant_id, id)`. This makes cross-tenant references impossible at the DB level.
- `created_at`, `updated_at TIMESTAMPTZ`, `created_by`, `updated_by UUID` on mutable tables; `version INT` on aggregates with optimistic locking.
- Money/qty `NUMERIC(18,4)`, rates `NUMERIC(7,4)`. Status columns are `TEXT` + `CHECK (status IN (...))` (easier migrations than PG enums).
- Archive with `archived_at` for master data only (A19).
- RLS enabled on every tenant-owned table (doc 06).

Tables are grouped by domain. "T" = tenant-owned. Global tables have no `tenant_id`.

## 1. Identity, tenancy, access

```mermaid
erDiagram
  users ||--o{ memberships : has
  tenants ||--o{ memberships : has
  tenants ||--o{ business_entities : owns
  tenants ||--o{ branches : owns
  business_entities ||--o{ branches : "bills for"
  memberships ||--o{ membership_roles : has
  roles ||--o{ membership_roles : assigned
  roles ||--o{ role_permissions : grants
  permissions ||--o{ role_permissions : in
  memberships ||--o{ membership_branches : "may access"
  branches ||--o{ membership_branches : ""
  users ||--o{ sessions : has
  sessions ||--o{ refresh_tokens : rotates
  tenants ||--o{ invitations : sends
  invitations }o--o{ roles : "pre-assigns"
```

| Table | Scope | Key columns / constraints |
|---|---|---|
| `users` | global | email (citext, unique), password_hash (argon2id), name, phone, email_verified_at, status, password_changed_at, is_platform_admin. Login lockout lives in Redis per email (doc 07), not in this table, so locks behave the same for unknown emails |
| `pending_registrations` | global | email, payload JSONB (business name, etc.), otp_hash, otp_expires_at, attempts, resend_count, last_sent_at, consumed_at, idempotency_key UNIQUE |
| `otp_codes` | global | user_id/email, purpose (`verify_email`,`reset_password`), code_hash, expires_at, attempts, consumed_at |
| `tenants` | global | name, slug UNIQUE, status (`onboarding`,`active`,`suspended`,`closed`), plan_code (C6), country, currency, timezone, owner_user_id, created_at |
| `tenant_settings` | T | 1:1 with tenant. date_format, fy_start_month, negative_stock_policy, reservation_enforcement BOOL, reservation_grace_hours (default 24), reservation_fallback_hours (default 72), invoice_cancellation_requires_approval BOOL, pricing_tax_mode (inclusive/exclusive), round_off_step, enabled_modules TEXT[], feature_flags JSONB |
| `business_entities` | T | legal_name, tax_regime (`gst_regular`, `gst_composition`, `unregistered`), tax_id (GSTIN), registration_state_code (derived from GSTIN), composition_declaration_text, address, is_default |
| `branches` | T | business_entity_id (composite FK), name, code (unique per tenant), address, state_code, timezone, phone, business_hours JSONB, status, is_default, negative_stock_policy / reservation_enforcement overrides (nullable) |
| `memberships` | T | user_id, status (`active`,`suspended`,`removed`), all_branches BOOL, joined_at. UNIQUE(tenant_id, user_id) |
| `membership_branches` | T | membership_id, branch_id |
| `roles` | T | name, key, is_system, is_owner, description. System templates live in code (`internal/permissions/templates.go`) and are cloned per tenant at registration; there are no template rows |
| `permissions` | global | key e.g. `orders.transfer`, module, page, action, description — seeded catalogue |
| `role_permissions` | T | role_id, permission_key |
| `membership_roles` | T | membership_id, role_id |
| `sessions` | global | user_id, device_name, user_agent, ip, created_at, last_seen_at, revoked_at |
| `refresh_tokens` | global | session_id, token_hash UNIQUE, family_id, expires_at, used_at, revoked_at (reuse detection) |
| `invitations` | T | email, role_ids UUID[], branch_ids UUID[], token_hash UNIQUE, status (`pending`,`accepted`,`revoked`,`expired`), expires_at, invited_by, accepted_user_id. Partial UNIQUE(tenant_id, email) WHERE status='pending' |
| `support_access_grants` | T | platform_user_id, requested_at, approved_by, scope (`read`/`write`), expires_at, revoked_at (A13) |

## 2. Onboarding & preferences

| Table | Scope | Key columns |
|---|---|---|
| `onboarding_progress` | T | 1:1 tenant. status (`not_started`,`in_progress`,`action_required`,`completed`), current_step, completed_at |
| `onboarding_steps` | T | step_key, status (`pending`,`completed`,`skipped`), required BOOL, data JSONB (draft values), completed_at, updated_by. UNIQUE(tenant_id, step_key) |
| `user_tours` | T | user_id, tour_key, status (`completed`,`dismissed`), updated_at; PK(tenant_id, user_id, tour_key). As built: only the outcome is stored; a tour not listed hasn't been seen |
| `user_preferences` | T + global row (tenant_id NULL) | user_id, theme, language, date_format, notification prefs JSONB |
| `menu_preferences` | T | user_id, workspace, items JSONB (ordered keys + hidden flags) |
| `table_preferences` | T | PK (tenant_id, user_id, table_key). columns JSONB array of `{key, visible, width}` in display order (empty = table defaults); saved_views JSONB array of `{id, name, query}` (≤ 20, names unique per table, case-insensitive). RLS like other tenant tables |
| `search_history` | T | user_id, query, entity_type, entity_id, searched_at |

## 3. Master data

```mermaid
erDiagram
  categories ||--o{ products : groups
  brands ||--o{ products : brands
  units ||--o{ products : "measured in"
  tax_classes ||--o{ products : "taxed by"
  products ||--o{ product_variants : has
  products ||--o{ product_images : shows
  files ||--o| product_images : "stored as"
  customer_groups ||--o{ customers : contains
  price_groups ||--o{ customers : "priced by"
  price_lists ||--o{ price_list_items : has
  product_variants ||--o{ price_list_items : priced
  customers ||--o{ customer_prices : "special price"
  price_groups ||--o{ price_group_items : has
```

| Table | Key columns |
|---|---|
| `categories` | name, parent_id (tree), sort_order |
| `brands`, `units` | name; units: code, decimals_allowed |
| `tax_classes` | name, jurisdiction (`IN-GST`), code (HSN/SAC) |
| `tax_class_rates` | tax_class_id, rate, cess_rate, effective_from, effective_to. EXCLUDE overlapping ranges per tax class (R7) |
| `tax_rule_sets` | global (no tenant_id, no RLS; read-only to the app roles, new versions arrive by migration). jurisdiction, version (e.g. `in-gst/2017-07`), effective_from, effective_to, validation_status (`draft`,`provisional`,`signed_off`,`unresolved`), signed_off_by, signed_off_at, notes. EXCLUDE: one set per jurisdiction on any date. Picked by supply date (R7) |
| `tax_rule_rows` | global. rule_set_id, row_key (T1…T6 place of supply, S1…S3 supplier regime), kind, position, conditions JSONB, provision, outcome JSONB, validation_status (`draft`,`provisional`,`signed_off`,`unresolved`), notes (R6). The seed of `in-gst/2017-07` must equal `gst.Version2017()` (integration test) |
| `products` | name, category_id, brand_id, unit_id, tax_class_id, has_variants, track_stock, status, archived_at. Images live in `product_images` |
| `product_images` | product_id, file_id (UNIQUE; a `product_image` file), position 0–9 (0 = primary; UNIQUE(product_id, position) DEFERRABLE INITIALLY DEFERRED, so a reorder can swap positions inside one transaction), created_by |
| `product_variants` | product_id, sku (unique per tenant), barcode (unique per tenant when not null), attributes JSONB, standard_price, mrp, cost_price, is_default. *Every product has ≥1 variant; transactions reference variants.* |
| `customer_groups` | name, parent_customer_id (billing account), credit_limit, credit_days |
| `customers` | code (unique per tenant, never reused; generated `C00001`… when blank), name, legal_name, type (`retail`,`business`), group_id, price_group_id (added with pricing, 3C), phone, email, gst_registration (`registered`,`unregistered`,`composition`,`sez`), gstin (required unless unregistered), state_code (= GSTIN prefix when registered), credit_limit, credit_days, opening_balance, approval_status (`pending`,`approved`,`rejected`), approval_note, reviewed_by, reviewed_at, status, notes, archived_at. Addresses live only in `customer_addresses` (no JSONB copies); documents snapshot the address they use |
| `customer_contacts`, `customer_addresses` | up to 20 each per customer; one primary contact; one default billing and one default shipping address (partial unique indexes). Addresses carry a GST state_code for place of supply |
| `tenant_counters` | (tenant_id, key) → next_value. Human-friendly codes only (customer codes); legal document numbers use gap-free series (R2) |
| `price_groups` / `price_group_items` | items: variant_id, branch_id (NULL = all branches), unit_id, price, effective_from/to. EXCLUDE overlapping ranges per (group, variant, branch scope, unit) — same level and scope only (R4) |
| `price_lists` / `price_list_branches` / `price_list_items` | branches via `price_list_branches` (no rows = all branches), channel (`retail`,`bulk`,`all`), effective_from/to, priority, sequence (UNIQUE per tenant; highest wins as final tie-break after highest priority and latest effective_from); items: variant_id, unit_id, price |
| `customer_prices` | customer_id, variant_id, branch_id (NULL = all branches), unit_id, price, effective_from/to. EXCLUDE overlapping ranges per (customer, variant, branch scope, unit). Overlaps with group/list prices are allowed by design (R4) |
| `customers.price_group_id` | added in 3C; changing it on an approved customer needs `customers.customer.approve` (commercial term, like credit) |

## 4. Inventory

| Table | Key columns |
|---|---|
| `stock_balances` | branch_id, variant_id, on_hand (physical), reserved, updated_at. PK(tenant_id, branch_id, variant_id). CHECK reserved ≥ 0. `available` = on_hand − reserved, computed in queries/views. on_hand changes only through `inventory.Post`; reserved changes only through `inventory.Reserve/Release` |
| `stock_movements` | branch_id, variant_id, qty (signed), movement_type (`opening`,`sale`,`sale_return`,`dispatch`,`delivery`,`handover`,`adjustment`,`transfer_out`,`transfer_in`,`damage`,`production_in`,`production_out`), source_type, source_id, unit_cost, occurred_at, posted_by. **Append-only** |
| `stock_reservations` | branch_id, variant_id, order_id, order_item_id, qty, status (`active`,`released`,`consumed`,`expired`), expires_at (recalculated when required_by_at changes; fallback policy when it's NULL), released_at, released_reason (`expired`,`cancelled`,`line_removed`,`transferred`). Index on (expires_at) WHERE status='active' for the expiry job. Partial UNIQUE(tenant_id, order_item_id, branch_id) WHERE status='active' (R1) |
| `stock_documents` | type (`adjustment`,`transfer`,`request`,`damage`,`production`), number, from_branch, to_branch, document_date, status, reason, notes, created_by, posted_by, posted_at |
| `stock_document_lines` | document_id, variant_id, qty, direction (`in`/`out`, used by production for produced vs consumed lines) |

Invariants (tested): `stock_balances.on_hand = SUM(stock_movements.qty)` and `stock_balances.reserved = SUM(active stock_reservations.qty)` per branch+variant.

**As built (Phase 5A):**
- `stock_balances` also holds `reorder_level` (NULL = no low-stock alert).
- `stock_movements` carries `balance_after`, and the app role has only SELECT/INSERT on it.
- `stock_documents` types are `opening`, `adjustment`, `damage`, `production`, `transfer` and `request`, with statuses `draft`, `posted`, `in_transit`, `received`, `submitted`, `fulfilled`, `rejected` and `cancelled`. Each document has `business_entity_id` (its numbering entity, from the branch); `number` is UNIQUE per (tenant, entity) and set when the document leaves draft. It also has `request_id` (the transfer fulfilling a request), `decision_note`, and `received_*` / `decided_*` columns.
- A trigger blocks deleting non-draft documents.
- `stock_document_lines` have `position` and `note`.
- `tenant_settings.negative_stock_policy` and `branches.negative_stock_policy` (override).
- `stock_reservations` arrives in Phase 6 with orders.

## 5. Sales: retail, orders, quotations, transfers, delivery

```mermaid
erDiagram
  customers ||--o{ orders : places
  branches ||--o{ orders : fulfils
  orders ||--o{ order_items : contains
  orders ||--o{ order_status_history : logs
  orders ||--o{ order_transfers : "moved by"
  quotations ||--o| orders : "converts to"
  orders ||--o{ dispatch_lines : "shipped in"
  dispatches ||--o{ dispatch_lines : contains
  dispatches ||--o| delivery_stops : "delivered via"
  delivery_runs ||--o{ delivery_stops : includes
  drivers ||--o{ delivery_runs : drives
  dispatches ||--o| invoices : "billed by (R10)"
```

| Table | Key columns |
|---|---|
| `order_types` | key (`retail`,`dc`,`cod`,`walkin`,`pickup` + custom), name, stock_deduction_point (`checkout`,`dispatch`,`delivery`,`handover`), invoice_issuance_point (`checkout`,`order_confirm`,`dispatch`,`handover`; may only be earlier than the legal default, R9), requires_delivery, requires_customer, active |
| `orders` | number, channel (`retail`,`bulk`), order_type_id, customer_id, branch_id, business_entity_id, pricing_date, confirmed_at, required_by_at, supply_status (`not_supplied`,`in_transit`,`partially_supplied`,`supplied`,`delivery_failed`,`uncertain`; derived from dispatches, R3/R10), supply_status_changed_at, bill_to / ship_to JSONB, tax_context JSONB (R6 facts), place_of_supply_state, place_of_supply_rule, tax_rule_version, contact, notes, status, fulfilment_status (counter board: `preparing`,`ready`,`handed_over`), subtotal, discount_total, tax_total, round_off, grand_total, stock_posted_at, invoice_status (`none`,`partial`,`full`; derived from order_items.invoiced_qty), version |
| `order_items` | order_id, variant_id, unit_id, qty, unit_price, price_source, price_source_ref_id, pricing_context JSONB (date, customer, price group, branch, channel, unit), is_price_overridden, dispatched_qty, invoiced_qty (CHECK 0 ≤ invoiced_qty ≤ qty; R10), discount, tax_class_id (snapshot), tax_rate (snapshot), tax_breakup JSONB, line_total. Prices are snapshots and never re-resolved (R4) |
| `order_status_history` | order_id, from_status, to_status, actor, reason, at |
| `quotations` / `quotation_items` | number, customer_id, valid_until, status (`draft`,`sent`,`approved`,`rejected`,`expired`,`converted`), converted_order_id |
| `order_transfers` | order_id, from_branch_id, to_branch_id, status (`requested`,`accepted`,`rejected`,`cancelled`), reason, requested_by, decided_by, decided_at. Partial UNIQUE(order_id) WHERE status='requested' (no duplicate pending transfers) |
| `drivers` | membership_id (nullable for external), name, phone, branch_ids, active |
| `delivery_runs` | branch_id, driver_id, run_date, status |
| `dispatches` | number, branch_id, customer_id, business_entity_id, place_of_supply_state, dispatched_at, dispatched_by, supply_status (`in_transit`,`supplied`,`delivery_failed`,`uncertain`), invoice_id. One removal of goods (R10) |
| `dispatch_lines` | dispatch_id, order_id, order_item_id, qty. Σ qty per order_item ≤ order_items.qty |
| `delivery_stops` | run_id, dispatch_id, sequence, status (`pending`,`out`,`delivered`,`failed`,`returned`), proof_file_id, signature_file_id, cod_expected, cod_collected, notes, delivered_at |
| `delivery_returns` | stop_id, variant_id, qty, reason (`returned`,`damaged`) → creates stock movements |
| `pos_sessions` | branch_id, user_id, opened_at, opening_cash, closed_at, closing_cash, expected_cash |

Retail sales are `orders` with `channel='retail'` — one order model, so reports, invoices and search are uniform.

**As built (Phase 6A):**
- **Deviation — retail vs bulk:** retail sales stay direct invoices issued at checkout (Phase 5B), so `orders`, `order_types`, `order_items`, `order_status_history` and `stock_reservations` serve the **bulk channel only**. `orders` omits `channel` and `fulfilment_status`, and `order_types` seeds `dc`, `cod`, `pickup` and `walkin` via `seed_order_types(tenant)` (no `retail` type).
- **`order_types`:** `is_system`, `stock_deduction_point` (`dispatch`, `delivery`, `handover`), `invoice_issuance_point` (`order_confirm`, `dispatch`, `handover`, constrained to be ≤ the legal point for `stock_deduction_point`), `requires_delivery`, `requires_customer`, `active`, `position`, `version`.
- **`orders`:** `number` is NULL while `status = 'draft'` and allocated gap-free (`ORD…` per business entity and FY) at confirmation; `draft_ref` is computed in the API. Stores bill-to snapshot (`customer_name`, `customer_phone`), `ship_to` JSONB, `order_date`, `required_by_at`, `status` (`draft`, `confirmed`, `in_progress`, `ready`, `completed`, `cancelled`), `supply_status`, `invoice_status`, GST/tax columns and totals, confirmation/cancellation metadata, and `version`. Trigger `orders_delete_guard` blocks deleting non-draft orders (A19).
- **`order_items`:** item/unit snapshot (`sku`, `name`, `hsn_code`, `unit_id`, `unit_code`), `qty`, price snapshot (`unit_price`, `standard_price`, `price_source`, `price_source_ref_id`, `price_overridden`), `discount_percent`, `discount`, `pricing_context` JSONB, tax snapshot columns (`tax_class_id`, `tax_rate`, `cess_rate`, `taxable_value`, `cgst`, `sgst`, `igst`, `cess`, `tax_total`, `line_total`), `dispatched_qty` and `invoiced_qty` (`0 ≤ qty` checks, R10).
- **`stock_reservations` & `expire_stock_reservations(p_limit)` (A1, R1):** partial unique index `(tenant_id, order_item_id, branch_id) WHERE status = 'active'` guarantees one active reservation per line. Because `stock_reservations` and `stock_balances` use `FORCE ROW LEVEL SECURITY`, `expire_stock_reservations(p_limit)` is a regular PL/pgSQL function (not `SECURITY DEFINER`, which `FORCE RLS` would still enforce against the function owner). Instead, explicit RLS policies (`platform_reservation_expiry ... TO nexus_platform USING (true) WITH CHECK (true)`) and `SELECT, UPDATE` grants let the worker run it cross-tenant on `nexus_platform` using `FOR UPDATE SKIP LOCKED`, adjust `stock_balances.reserved`, mark reservations `expired`, and write system `audit_logs` rows.
- **Settings:** `tenant_settings` adds `reservation_enforcement`, `reservation_grace_hours` and `reservation_fallback_hours`; `branches` adds nullable `reservation_enforcement`.

**As built (Phase 6B):**
- **`quotations`, `quotation_items`, `quotation_status_history`:** `number` (`QT…`, gap-free) is NULL while `draft` and allocated on `send` (or direct `approve`). `quotation_date` is the branch business date (pricing date R4); `valid_until` (date) + `expires_at` (end of `valid_until` in the branch's timezone) drive expiry. Trigger `quotations_delete_guard` blocks deleting non-draft quotations (A19). `orders.quotation_id` links converted draft orders back to their quotation (reverting the quotation if the draft order is deleted).
- **`expire_quotations(p_limit)`:** regular PL/pgSQL function called by the worker as `nexus_platform` using `FOR UPDATE SKIP LOCKED` and explicit platform RLS policies on `quotations` and `quotation_status_history`, marking lapsed `sent`/`approved` quotations as `expired` with status history and system `audit_logs` rows.

**As built (Phase 6C):**
- **`order_transfers`:** `from_branch_id`, `to_branch_id` (`CHECK from <> to`), `status` (`requested`, `accepted`, `rejected`, `cancelled`), `reason`, `decision_note`, `requested_*`, `decided_*`, `version`. Partial unique index `(tenant_id, order_id) WHERE status = 'requested'` allows at most one pending transfer per order. No DELETE grant to `nexus_app` (full transfer history kept). `orders.Cancel` closes any `requested` transfer under the order lock.
- **Reservation move (R5):** `inventory.MoveReservations` locks active reservations (`FOR UPDATE`), marks source rows `released` (`transferred`), creates active destination rows preserving `expires_at`, updates `stock_balances.reserved` in `(branch, variant)` order, and enforces destination `reservation_enforcement` (A1). `order_transfer.*` events are written to `outbox_events` in the same transaction.

**As built (Phase 6D):**
- **`dispatches` & `dispatch_lines`:** `dispatches` (`number` `DSP…`, `supply_status` `in_transit|supplied|delivery_failed|uncertain`, `stock_posted_at`, `invoice_id`, `dispatched_*`, `delivered_*`) and `dispatch_lines` (`order_id`, `order_item_id`, `variant_id`, `qty`, `UNIQUE(tenant_id, dispatch_id, order_item_id)`).
- **Invoice traceability (`invoices`, `invoice_items`, `invoice_orders`):** `invoices` adds `is_early` + `early_reason` (CHECK `early_reason` required when `is_early`); `invoice_items` adds `order_id`, `order_item_id`, `dispatch_line_id`; `invoice_orders` (`invoice_id`, `order_id`, `active`) links orders to invoices. `billing.CreateOrderInvoiceTx` creates finalised bulk invoices using the order line's stored price snapshot (R4) and posts AR ledger entries.
- **Stock deduction (C2) & reservation consumption:** `inventory.ConsumeOrderLines` reduces/marks `consumed` active reservations before `inventory.Post` posts `dispatch`, `delivery` or `handover` movements.

**As built (Phase 6E):**
- **`files.kind`:** extended with `'delivery_proof'` and `'delivery_signature'` (JPEG/PNG ≤ 5 MB, EXIF-stripped on confirm; downloadable by `orders.order.view`, `orders.delivery.execute`, or `orders.delivery.manage`).
- **`drivers` & `driver_branches`:** `membership_id` is nullable (for external/third-party drivers) with partial unique `(tenant_id, membership_id)` when present; `driver_branches` restricts runs per driver by branch.
- **`delivery_runs` (`RUN…`), `delivery_stops`, `delivery_returns`:** `delivery_stops` enforces deferred unique `(run_id, sequence)` and partial unique `(tenant_id, dispatch_id) WHERE status IN ('pending', 'out', 'delivered')` so failed dispatches can be re-assigned to another run. Stop delivery/failure records `delivery_returns` (`returned` | `damaged`), collects COD via `billing.RecordDeliveryCODTx`, posts C2/return/damage movements, and syncs dispatch, order, and run statuses.

## 6. Billing & receivables

```mermaid
erDiagram
  invoices ||--o{ invoice_items : contains
  invoice_items }o--|| order_items : "traces to"
  payments ||--o{ payment_allocations : allocates
  invoices ||--o{ payment_allocations : "paid by"
  credit_notes ||--o{ payment_allocations : "applied as"
  customers ||--o{ ledger_entries : "AR ledger"
```

| Table | Key columns |
|---|---|
| `financial_years` | name, start_date, end_date, status (`open`,`closing`,`closed`) |
| `accounting_periods` | fy_id, month, status (`open`,`locked`), locked_by, locked_at |
| `number_series` | business_entity_id, doc_kind, fy_id, prefix, next_value, padding. UNIQUE(tenant, entity, doc_kind, fy) |
| `invoices` | doc_kind (`tax_invoice`,`bill_of_supply`), draft_ref, number (NULL while draft; set at finalisation, R2), business_entity_id, branch_id, customer_id, invoice_date, due_date, supplier_gstin, supplier_state, place_of_supply_state, place_of_supply_rule, tax_rule_version, tax_rule_row, tax_context JSONB (inputs snapshot, R7), is_early (invoiced before fulfilment milestone), early_reason, status (`draft`,`discarded`,`finalised`,`cancelled`), discarded_by, discarded_at, discard_reason, payment_status (`unpaid`,`partial`,`paid`), version. **Overdue is computed** from due_date and amount outstanding. UNIQUE(tenant, entity, doc_kind, fy_id, number) WHERE number IS NOT NULL. CHECK (status IN ('draft','discarded') OR number IS NOT NULL). The app role has **no DELETE grant** on `invoices`/`invoice_items`; unwanted drafts become `discarded` (no number was used) |
| `invoice_cancellations` | invoice_id (UNIQUE), reason, requested_by, requested_at, approved_by, approved_at, status (`requested`,`review_required`,`approved`,`rejected`,`completed`), supply_facts_confirmed JSONB, reviewed_by, reviewed_at, reversal_ledger_entry_id, completed_at. Separate from draft discards (R2, R3) |
| `invoice_items` | order_id, order_item_id, dispatch_line_id (nullable for retail and early invoices), qty (the dispatched or invoiced quantity, R10); copied **exactly** from order items with the price snapshot (unit_price, price_source, price_source_ref_id, pricing_context) — never re-resolved; tax_breakup JSONB (cgst/sgst/igst/cess; empty for bill_of_supply) |
| `invoice_orders` | invoice_id, order_id, active BOOL. Link for lookup only; an order may be on several invoices (one per dispatch). **Duplicate billing is prevented at quantity level** via order_items.invoiced_qty (R10). `active` becomes false only when the draft is discarded or the cancellation workflow completes, which also reduces invoiced_qty |
| `credit_notes` / `credit_note_items` | number, invoice_id, reason, status, totals |
| `payment_modes` | key, name, type (`cash`,`upi`,`card`,`bank`,`cheque`,`other`), active |
| `payments` | number, customer_id (nullable for walk-in retail), branch_id, mode_id, amount, received_at, reference, status (`recorded`,`reconciled`,`cancelled`), unallocated_amount |
| `payment_allocations` | payment_id or credit_note_id, invoice_id, amount. CHECK amount > 0 |
| `refunds` | payment_id / credit_note_id, amount, mode_id, reason |
| `ledger_entries` | customer_id, entry_date, doc_type, doc_id, debit, credit, fy_id. **Append-only AR sub-ledger** (C1). Opening balance and FY carry-forward are entries too |
| `fy_closings` | fy_id, status, started_by, completed_at, summary JSONB |

Customer outstanding = `SUM(debit − credit)` from `ledger_entries` (cached in a `customer_balances` table updated in the same tx). Group balance = sum over outlets (A6) — no duplicate entries.

**As built (Phase 5B):**
- **Opening balance:** stays on `customers.opening_balance`; outstanding = opening balance + Σ ledger. It can't change once the customer has ledger entries.
- **`invoices`:** carries `channel`, the bill-to snapshot (`customer_name`, `customer_phone`, `customer_gstin`), `supplier_regime`, `inter_state`, `tax_rule_rows[]`, `tax_validation_status`, `declaration`, `pricing_tax_mode`, the CGST/SGST/IGST/cess totals, `amount_paid` and `payment_status` (both checked by constraints). `number` is UNIQUE per (tenant, entity); the prefix carries the kind and financial year. `order_id`, early-invoice, discard and cancellation columns arrive with Phases 6/7.
- **`invoice_items`:** tax amounts are columns (`cgst`, `sgst`, `igst`, `cess`), not JSONB, plus an item snapshot (`sku`, `name`, `hsn_code`, `unit_code`).
- **`payments`:** `source` is `pos_sale` (counter tender, no number, fully allocated to its invoice) or `receipt` (numbered, customer required). `tendered` records the cash handed over.
- **`payment_allocations`:** links payments to invoices only; credit notes come in Phase 7.
- **`ledger_entries`:** has `branch_id` and `doc_number`; `doc_type` is `invoice` or `payment` for now. No `fy_id`: the FY is derived from `entry_date`.
- **`tenant_settings`:** gains `pricing_tax_mode` and `round_off_step`.
- **`seed_payment_modes(tenant)`:** called at registration.

**As built (Phase 5C):**
- **`pos_sessions`:** branch, `opened_by`, `opening_float`, `status` (`open`, `closed`), `closed_by`/`closed_at`, `expected_cash`, `counted_cash`, `cash_difference` (CHECK = counted − expected), `closing_note`, version. One open session per cashier per branch (partial unique index). Sales lock their session FOR SHARE and closing locks it FOR UPDATE, so a close waits for sales in flight.
- **`invoices`** gains `pos_session_id`, `discount_total`, `amount_credited` and `counter_status` (`preparing`, `ready`, `handed_over`). CHECK amount_paid + amount_credited ≤ grand_total; `payment_status` is computed on both.
- **`invoice_items`** gains `discount`, `price_overridden` and `returned_qty` (CHECK ≤ qty). The app role may update only `returned_qty`.
- **`payments`** gains `pos_session_id`.
- **`credit_notes`:** number (`CN…`, per entity), entity, branch, invoice, customer, session, `credit_date`, reason, the tax totals, round-off and `grand_total`, split into `applied_to_invoice`, `refunded` and `kept_on_account` (CHECK they add up). Issued only; no update or delete for the app role.
- **`credit_note_items`:** the returned `invoice_item_id`, qty, `restock` and the reversed tax columns.
- **`refunds`:** credit note, branch, session, payment mode, amount, reference. Insert only.
- **`ledger_entries.doc_type`** adds `credit_note` (credit) and `refund` (debit). `payment_allocations` still links payments only; a credit note settles its own invoice through `amount_credited`.

**As built (Phase 7A):**
- **`invoices`** gains `discarded_by`, `discarded_at`, and `discard_reason` (`CHECK` enforces non-empty `discard_reason` and `discarded_at` when `status = 'discarded'`). Bulk draft invoices hold `number = NULL` (generated `draft_ref` via `DRAFT-xxxxxxxx`) and reserve `order_items.invoiced_qty` (`invoice_orders.active = true`) without writing AR ledger entries until `POST /invoices/{id}/finalise`. Discarding a draft marks `status = 'discarded'`, decrements `invoiced_qty`, and deactivates `invoice_orders`.
- **`invoice_cancellations`:** `(id, tenant_id, invoice_id, reason, status ['requested','review_required','approved','rejected','completed'], supply_facts_confirmed JSONB, decision_note, requested_by/at, reviewed_by/at, approved_by/at, reversal_ledger_entry_id, completed_at, updated_at, version)` with partial unique `(tenant_id, invoice_id) WHERE status <> 'rejected'`, full tenant isolation (RLS/FORCE RLS), and grants to `nexus_app`.
- **`ledger_entries.doc_type`** adds `invoice_reversal` (credit) and `payment_reversal` (debit); finalised unsettled invoice cancellation posts an `invoice_reversal` credit row linked by `reversal_ledger_entry_id`.

**As built (Phase 7B):**
- **`payments`** expands `status` CHECK to `('recorded','reconciled','cancelled')` and adds `reconciled_by`/`reconciled_at`/`reconcile_reference`, `cancelled_by`/`cancelled_at`/`cancel_reason`.
- **`payment_allocations`** drops its single-allocation unique constraint in favour of a non-unique pair index (`payment_allocations_pair_ix`) so subsequent allocations remain append-only (`nexus_app` retains `SELECT, INSERT` only); allocations for `cancelled` payments are ignored at read time.
- **`refunds`** makes `credit_note_id` nullable and adds `customer_id`, `payment_id`, `refund_date`, `reason` (`CHECK` enforces either `credit_note_id` or standalone `customer_id + reason`).

**As built (Phase 8A):**
- **`financial_years`** adds `closed_by`, `closed_at`, `reopened_by`, `reopened_at`, and `version`.
- **`accounting_periods`:** `(id, tenant_id, fy_id, name, period_no 1..12, start_date, end_date, status ['open','locked'], locked_by/at/lock_reason, reopened_by/at/reopen_reason, version)` with non-overlapping `EXCLUDE USING gist`, RLS/FORCE RLS, and `SELECT, INSERT, UPDATE` grants to `nexus_app`. `rowops.CheckOpenPeriod` guards `receivables.Post`, walk-in `checkout`/`credit_notes`, and stock document posting (`PERIOD_LOCKED`, `FINANCIAL_YEAR_CLOSED`).
- **`fy_closings`:** tracks async `finance:fy_close` worker jobs (`queued`, `running`, `completed`, `failed`), partial unique active job per `(tenant_id, fy_id)`, `carry_forward_count`, `total_receivables`, and structured JSONB closing snapshot without double-counting `customer_balances`.

## 7. Platform services

| Table | Key columns |
|---|---|
| `notifications` | user_id, seq BIGSERIAL, type, severity, title, body, entity_type, entity_id, link, dedupe_key, read_at, archived_at. UNIQUE(tenant_id, user_id, dedupe_key) |
| `notification_preferences` | `(tenant_id, user_id, event_type)` PK; `in_app`, `push`, `email` flags |
| `notification_devices` | user_id, fcm_token UNIQUE, platform, device_name, last_seen_at, revoked_at |
| `recent_searches` | `(tenant_id, user_id, lower(query))` unique upsert, `types`, `entity_type`, `entity_id`, `label`, `link`, capped per user (plus `pg_trgm` GIN indexes on orders/invoices/payments/branches) |
| `print_templates` | doc_type (`invoice`,`pos_receipt`,`order`,`quotation`,`payment`,`credit_note`,`statement`), paper (`a4p`,`a4l`,`t58`,`t80`), name, is_default (partial unique per tenant+doc_type), current_version, version |
| `print_template_versions` | template_id, version, config JSONB (`header_title`, `show_logo`, `show_gstin`, `show_hsn`, `show_tax_breakup`, `show_qr`, `footer_text`, `accent_color`), created_by |
| `files` | kind (`product_image`,`import`,`export`), filename, content_type (detected at confirm), size_bytes, storage_key (CHECK = `tenants/{tenant_id}/{kind}/{id}`), status (`pending`,`ready`), sha256, width, height (images), created_by, confirmed_at. CHECK ready ⇔ confirmed_at and sha256 set |
| `import_jobs` / `import_rows` | kind (`products`,`customers`,`price_list_items`), file_id, options JSONB (e.g. price_list_id), caller JSONB (visibility captured at creation), status (`queued`,`validating`,`validated`,`committing`,`completed`,`failed`), mode (`skip_duplicates`,`update_existing`), counts (total, error, create, update, committed, skipped, failed), error, timestamps, created_by; rows: row_no, data JSONB, errors JSONB, status (`valid`,`error`,`committed`,`skipped`,`failed`), action (`create`,`update`), target_id, message. CHECK error rows ⇔ non-empty errors |
| `export_jobs` | kind (`products`,`customers`,`price_list_items`,`report`), format (`csv`,`xlsx`), params JSONB, caller JSONB, status (`queued`,`running`,`completed`,`failed`), row_count, error, file_id (an `export` file), created_by, completed_at |
| `audit_logs` | actor_type, actor_id, action, entity_type, entity_id, before/after JSONB, reason, request_id, ip, at. Append-only, partitioned by month |
| `support_access_grants` | `(tenant_id, platform_user_id)` time-boxed (1–24h) support grants (`read`/`write`), status `requested|approved|rejected|revoked`, `approved_by/at`, `expires_at`, `revoked_by/at`, FORCE RLS for active tenant or requesting admin (10A) |
| `outbox_events` | event_type, aggregate_id, payload JSONB, created_at, published_at. Partial index on unpublished |
| `idempotency_keys` | user_id, key, route, request_hash, response_status, response_body, expires_at. UNIQUE(tenant_id, user_id, key) |

## Key indexes (initial)
- `(tenant_id, branch_id, status, required_by_at)` on orders — dashboard.
- `(tenant_id, customer_id, invoice_date DESC)` on invoices; `(tenant_id, payment_status, due_date)` for ageing.
- `(tenant_id, branch_id, variant_id, occurred_at)` on stock_movements.
- `(tenant_id, user_id, seq)` on notifications — SSE replay.
- `pg_trgm` GIN on customers.name, products.name, variants.sku/barcode, orders.number — global search.
