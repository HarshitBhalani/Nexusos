# 00 — Decisions & Assumptions

Confirmed decisions (C) were made by the product owner. Assumptions (A) are engineering defaults; change them by editing this file before the affected phase starts.

## Confirmed business decisions

| ID | Topic | Decision |
|---|---|---|
| C1 | Accounting depth | V1 = customer receivables + payment tracking (AR sub-ledger). No general ledger. Schema must not block adding double-entry later. |
| C2 | Stock deduction point | Depends on transaction type: **Retail** → at checkout. **Delivery Challan (DC)** → at delivery confirmation. **COD** → at dispatch. **Pickup** → at handover. **Walk-in bulk** → at handover (same as Pickup). Returns always create stock movements; nothing edits balances directly. |
| C3 | Invoicing | One invoice per order by default. Consolidated invoicing (many orders of one customer → one invoice) is an optional, tenant-enabled feature, limited by the legal issuance point (R9): one invoice may cover several orders of the same customer only when they leave in the same dispatch (R10). Month-end consolidation is out of V1. |
| C4 | POS offline | Online-only in V1. Provide offline screen, connectivity detection, cached products/customers for browsing, and safe recovery (no lost or duplicated sales). No offline selling. |
| C5 | Market | India-first with GST. Tax engine pluggable per jurisdiction. Core code has no GST-specific fields outside the tax module. |
| C6 | SaaS billing | Out of V1. `tenants.plan_code` + feature-flag lookup exist so plans can be added later without schema rewrites. |

## Engineering assumptions

| ID | Topic | Assumption |
|---|---|---|
| A1 ✅ | Stock reservation | Confirmed bulk orders create **soft reservations** (`stock_reservations`). Three quantities are tracked separately: **physical** (`on_hand`), **reserved**, **available** (= physical − reserved). By default reservations don't block sales; tenant setting `reservation_enforcement` (off/on, overridable per branch) makes sales that would consume reserved stock fail with `INSUFFICIENT_AVAILABLE_STOCK`. See R1. |
| A2 | Negative stock | Tenant setting with three values: `allow`, `warn`, `block`. Default `warn`. Overridable per branch. As built (5A): `warn` refuses with `NEGATIVE_STOCK_WARNING` and the affected lines until the user confirms; `block` can't be confirmed past. |
| A3 ✅ | Invoice timing | Retail: receipt = tax invoice (or Bill of Supply, A10), created finalised at checkout. Bulk: invoice timing follows the order type's **legal invoice-issuance point** (R9), which is configured separately from its stock-deduction point (C2). The invoice must be finalised no later than that point; the system finalises it automatically there, and the milestone transition is blocked if finalisation fails. Users with `invoices.invoice.create_early` may invoice earlier; early invoicing is audited with a reason. Duplicate billing is prevented at order-line quantity level (R10), so the automatic step only invoices quantities not yet invoiced. Consolidated invoicing = one invoice per dispatch (R10). See R3. |
| A4 ✅ | Number series | One series per (business entity, document kind, financial year), optional branch prefix. **Drafts have no final number** (they show a draft reference like `DRAFT-7F3K`). The final number is allocated **at finalisation**, inside the finalisation transaction, under a row lock, so finalised numbers are sequential with no gaps. Cancelled invoices keep their number and record. Numbers are never deleted or reused. See R2. |
| A5 ✅ | Price resolution order | 1. Customer-specific price → 2. Customer's price group → 3. Applicable price list → 4. Product standard price. Conflict and effective-date rules in R4. Manual override needs `pricing.override` permission and is audited. |
| A6 ✅ | Customer groups | A group has a parent account. Outlets are customers linked to the group. Credit limit can be set at outlet and/or group level; both are checked. Group balance is a **computed sum** of outlet ledgers, never a separate ledger entry. |
| A7 ✅ | Order transfer ownership | On acceptance, the **destination branch** owns fulfilment, stock operations, delivery and invoicing. Payments already received stay recorded against their original receipt and remain allocatable to the order regardless of branch. Transfer is allowed only while the order has **no stock posted and its invoice state allows it** (R3). Acceptance releases the source reservation and creates the destination reservation in one transaction (R5). Full transfer history is kept. |
| A8 ✅ | Production entries | V1: manual production entry recording produced variant, quantity, branch, production date, user, notes, plus optional manually entered raw-material consumption lines. Each line posts a stock movement (`production_in` / `production_out`). Recipe/BOM auto-consumption is post-V1. |
| A9 | Rounding | Line tax computed per line, rounded to 2 decimals (half-up). Invoice total rounded to nearest ₹1 with a separate `round_off` line (tenant-configurable: off / 0.05 / 0.50 / 1.00). As built (5B): default 1.00, halves round up. With tax-inclusive pricing (the default `pricing_tax_mode`), the taxable value is chosen so that taxable value + tax equals the shelf price whenever a 2-decimal split allows it. |
| A10 ✅ | GST | India-first. CGST + SGST for intra-state supplies, IGST for inter-state supplies, decided by **supplier registration state vs place of supply** under the R6 rules engine (versioned, R7), not by comparing branch states. HSN/SAC per product. Entities under the **composition scheme** issue a **Bill of Supply** (no tax charged or shown, mandatory composition declaration text) instead of a tax invoice, with its own number series. E-invoicing (IRN) and e-way bills are **out of V1**. |
| A11 | Email | `mailer.Sender` abstraction with two drivers: `log` (local/test only: messages, incl. codes, go to the worker log; no Mailpit container) and `smtp` (STARTTLS or TLS on 465). Production provider (SES/Resend/Postmark via SMTP) chosen at deploy time. SMS OTP out of V1. |
| A12 | Login method | Email + password, email OTP for registration verification and password reset. Optional "login with email OTP" toggle per tenant later. 2FA (TOTP) post-V1 but schema-ready. |
| A13 | Support access | Platform admin requests access → tenant owner approves → time-boxed grant (max 24h, read-only by default) → every request audited with `actor_type = platform_support`. |
| A14 | Languages | English UI in V1, i18n keys from day one (react-i18next). |
| A15 | Money representation | DB `NUMERIC(18,4)` for amounts/quantities, `NUMERIC(7,4)` for rates. Go `shopspring/decimal`. JSON as **strings**. Frontend `decimal.js`. No float anywhere. |
| A15b ✅ | Sale units | One selling unit per variant in V1. The unit is still stored in price scopes and order/invoice line snapshots. No unit conversions or multiple selling units until that feature is designed. |
| A16 | Currency | One base currency per tenant (INR default). No multi-currency transactions in V1. |
| A17 | Time | All timestamps `TIMESTAMPTZ` UTC. Business dates (order date, invoice date) are `DATE` in branch time zone. |
| A18 | Financial year | Default April–March for India. Period locks block posting into closed months; reopening requires `finance.period.reopen` and is audited. |
| A19 | Deletes | Transactional documents are never deleted — they're cancelled/reversed. Master data (products, customers) uses `archived_at`. Unused drafts of non-financial documents (orders, quotations, stock documents) may be hard-deleted. Draft invoices are never deleted; they're marked `discarded` (R2). |
| A20 | Hosting | Single region, Docker containers, managed Postgres + Redis in production. Kubernetes not required for V1. |

## Business rules (locked 2026-12-04)

| Rule | Final decision |
|---|---|
| R1 | Reservation expiry = required-by + grace period; 72-hour fallback from confirmation when required-by is absent |
| R2 | Only three invoice lifecycle transitions; drafts never consume numbers |
| R3 | Transfer eligibility depends on invoice links and *completed* discard/cancellation workflows; cancellation depends on supply status |
| R4 | No overlapping dates within the same pricing level and scope; deterministic price-list selection; immutable price snapshots |
| R5 | Transfer acceptance moves reservations in one controlled transaction |
| R6 | IGST Act-based decision table; no override for statutory prohibitions; ambiguous cases never silently decided |
| R7 | Versioned tax rules, rates and calculation facts |
| R8 | Mandatory GST practitioner sign-off before production release |
| R9 | Invoice issuance follows the legal issuance point, independent of stock deduction |
| R10 | One invoice per dispatch; consolidation only within the same dispatch; quantity-level duplicate-billing guard; no invoice after dispatch |

Three rules that must never be broken:
1. A user override never bypasses a GST legal restriction.
2. An active draft or issued invoice never moves silently with an order to another branch.
3. Historical order and invoice prices are never recalculated from current pricing configuration.

The official CBIC / India Code provisions are the legal baseline for R6–R9. The practitioner validates the implemented rules against the law and applicable notifications at release time.

### R1 — Stock reservations
- `stock_balances` stores `on_hand` (physical) and `reserved`. `available = on_hand − reserved` is computed, never stored separately. All three are shown wherever stock is shown.
- One active reservation per (order line, branch), enforced by a partial unique index. Re-confirming or editing an order **adjusts** the existing reservation; it never adds a second one.
- Reservations are created when a bulk order is confirmed and adjusted when confirmed lines change.
- Released on: order cancellation, order line removal, transfer acceptance (moved, R5), or **expiry**. Marked `consumed` when the order's stock movement is posted.
- **Expiry** (both durations are tenant settings):
  - With a required-by time: `expires_at = required_by_at + reservation_grace_hours` (default 24h).
  - Without one: `expires_at = orders.confirmed_at + reservation_fallback_hours` (default 72h). The reference is the order's **original confirmation timestamp**, never the time a job runs. No reservation is indefinite.
  - Changing the required-by time recalculates `expires_at` in the same transaction.
  - The expiry job releases **only the reservation**. It never cancels or closes the order.
  - The job is idempotent: it selects `status = 'active' AND expires_at <= now()` under `FOR UPDATE SKIP LOCKED` and updates status and `reserved` in one transaction, so a retry finds nothing left to release.
  - Each release records `released_at`, `released_reason` (`expired`, `cancelled`, `line_removed`, `transferred`), an audit entry and a notification to the order owner.
- Every reservation change updates `stock_balances.reserved` in the same transaction under the balance row lock.
- **Enforcement off (default):** reservations are informational. They reduce the displayed available stock but never block another sale. **Enforcement on:** a sale that would take available stock below zero fails with `INSUFFICIENT_AVAILABLE_STOCK`.

### R2 — Invoice numbering and lifecycle
- Lifecycle: `draft → finalised`, `draft → discarded`, `finalised → cancelled` (only through the cancellation workflow, R3). No other transitions.
- **Drafts** carry only a `draft_ref`; they never consume an invoice number.
- **Discarded drafts** stay in the database, record `discarded_by`, `discarded_at` and `discard_reason`, can't be edited or finalised again, don't consume a number, and don't block order transfer.
- **Finalisation** allocates the number atomically: `UPDATE number_series … SET next_value = next_value + 1 RETURNING` inside the finalisation transaction, which holds the series row lock until commit. Concurrent finalisations serialise on the lock; a rolled-back finalisation also rolls back the counter, so no gap is left.
- `UNIQUE (tenant_id, business_entity_id, doc_kind, fy_id, number)` as a final guard. Numbers are consecutive and unique per series per financial year.
- **Cancelled** invoices keep their number, their record and a separate `invoice_cancellations` record. Cancellation is a different workflow and audit trail from discarding a draft.
- No deletes: the app database role has no DELETE grant on invoice tables, and the service layer exposes no delete operation.
- Separate series per document kind: `tax_invoice`, `bill_of_supply`, `credit_note`, `payment_receipt`, `order`, `quotation`, `stock_document`.

### R3 — Transfer eligibility, supply status and cancellation

**Supply status** is tracked on each order, separately from stock deduction. Stock deduction is an internal inventory event and is never used as the legal test.

| `supply_status` | Set when |
|---|---|
| `not_supplied` | Default. Goods not yet removed for delivery or made available to the recipient |
| `in_transit` | Goods removed for delivery (dispatch), not yet confirmed delivered |
| `supplied` | Delivery confirmed, handed over, or retail checkout completed |
| `delivery_failed` | Delivery attempt failed and goods are coming back; supply outcome to be confirmed |
| `uncertain` | Set by a user, or by the system when the facts conflict (e.g. delivery recorded and later disputed) |

**Transfer eligibility.** An order can be transferred only if `supply_status = not_supplied`, no stock has been deducted, and its invoice state allows it:

| Invoice state for the order | Transfer allowed? |
|---|---|
| No invoice | ✅ Yes |
| Active draft invoice | ❌ No |
| Discarded draft | ✅ Yes |
| Finalised invoice | ❌ No |
| Finalised invoice cancelled through the **completed** cancellation workflow | ✅ Yes |

Eligibility is computed from the order's dispatches and its invoice lines (R10) and their discard/cancellation records, **never from an invoice status field alone**. Status is changed only by the invoice service, and a cancelled status without a completed cancellation record doesn't unlock anything.

**Correcting a finalised invoice depends on supply status:**

| Supply status of every covered order | Path |
|---|---|
| All `not_supplied`, invoice issued in error | **Cancellation workflow** allowed, subject to applicable GST requirements (e.g. the invoice's tax period must not be locked/reported, A18) |
| Any `supplied` | Cancellation blocked. Use the **credit note** workflow (goods returned, deficient goods, price/quantity correction) with a return stock movement where goods come back |
| Any `in_transit`, `delivery_failed` or `uncertain` | Automatic cancellation **blocked**. The request goes to `review_required`; a reviewer with `invoices.invoice.cancel_review` records the confirmed supply facts, after which the matching path above applies |

- Cancellation workflow: request with reason (`invoices.invoice.cancel`) → optional approval (tenant setting `invoice_cancellation_requires_approval`) → in one transaction: AR reversal ledger entry, invoice `cancelled`, `invoice_orders.active = false`, cancellation record `completed`, audit, outbox. Only then is the order re-evaluated for transfer.
- Three separate workflows with separate records: **invoice cancellation** (before supply), **credit notes/returns** (after supply), **inventory reversal** (stock movement, only when goods physically come back or a posted movement was wrong).
- While an order has an active draft or a finalised invoice, edits to its prices and quantities are blocked.
- **As built (5C), retail:** a counter sale is supplied at checkout, so it is never cancelled. It is corrected only with a credit note (`POST /invoices/{id}/credit-notes`), which reverses tax in proportion to the returned lines and posts a `sale_return` movement for goods put back on the shelf. Credit notes on one invoice never exceed it, and the last return of a line reverses exactly what is left.

### R4 — Pricing resolution, snapshots and conflicts
- Precedence: 1. Customer-specific price → 2. Customer's price group → 3. Applicable price list → 4. Standard price.
- Effective window is `[effective_from, effective_to)`; `effective_to` NULL means open-ended. Evaluated on the line's pricing date (order date, or quotation date if converted from a still-valid quotation).
- **Overlap rule:** overlapping windows are rejected only for records that **compete within the same level and the same scope**. Overlaps **between levels** are allowed and expected, because a customer-specific price is meant to override a group price.
  - Customer-specific scope = (customer, variant, branch or all-branches, sale unit).
  - Price-group scope = (price group, variant, branch or all-branches, sale unit).
  - Enforced by exclusion constraints on those scopes. One sale unit per variant in V1 (A15b).
  - **Within** the customer and price-group levels, a price for the sale's branch beats an all-branches price (both may be in force, since they are different scopes).
  - A product's unit can't change while any price references it (`409 UNIT_IN_USE`), so prices are never silently re-denominated.
- **Price lists:** several may apply (branch, channel). Winner = **highest** `priority` → **most recent** `effective_from` → **highest** `sequence` (tenant-configured ordering number, unique per tenant). A list applies when it is active and not archived, its window covers the pricing date, its channel is the sale's channel or `all`, and it lists the branch (or no branches = all). Price lists have no per-branch tie-break of their own.
- Walk-in sales (no customer) skip the customer and price-group levels.
- **Snapshot on order lines:** `unit_price`, `unit_id`, `price_source` (`customer_price` / `price_group` / `price_list` / `standard` / `manual_override`), `price_source_ref_id`, and `pricing_context` (pricing date, customer, price group, branch, channel, unit).
- **Invoice lines copy the order line's stored values exactly.** Invoicing never resolves prices again. Editing a price list later never changes existing documents.

### R5 — Transfer acceptance transaction
In one transaction, with locks taken in a fixed order (order → transfer → stock balances sorted by branch, variant):
1. Lock the order and the transfer request (`FOR UPDATE`).
2. Re-check eligibility (R3): transfer still `requested`, order not cancelled, `supply_status = not_supplied`, no stock posted, invoice state allows transfer, and the acting user has access to the destination branch.
3. Release source reservations (decrement source `reserved`, reason `transferred`).
4. Create destination reservations (increment destination `reserved`), applying destination enforcement rules (A1). Expiry is carried over unchanged.
5. Update `orders.branch_id`, bump `version`, append `order_status_history`, mark transfer `accepted`.
6. Write the audit record and an outbox event (notifies both branches).

Any failure rolls back the whole operation, so the order never ends up with no reservation or with two. Transfer history is never overwritten.

### R6 — GST place-of-supply decision table
GST is a **decision table** that applies statutory conditions and their express overrides. It is not an ordered list of clauses and not a comparison of branch states.

**Supplier state** = state of the GST registration (GSTIN) that legally makes the supply. Each branch is mapped to the business entity / GST registration that supplies from it; the branch address is not used.

**Facts captured on every sale** (stored as the `tax_context` snapshot):
recipient registration status and GSTIN; recipient SEZ status; bill-to party; ship-to destination; whether goods are delivered to another person on the direction of a third person (bill-to-ship-to); whether the supplier moves the goods; movement termination state; billing and delivery addresses recorded on the invoice; location of goods at delivery.

**Evaluation steps:**
1. Is the recipient an SEZ developer/unit? (s.7(5)(b): always inter-state.)
2. Is the recipient registered?
3. Does a third-party bill-to-ship-to arrangement exist?
4. Apply the matching row below, with its express overrides.
5. Record the facts, the selected provision, the row ID and the result.
6. If no row matches with status `provisional` or `signed_off`, **block finalisation** with `TAX_RULE_UNRESOLVED`. Never silently choose a clause.

**Decision table (goods, V1 scope):**

| Row | Recipient | Third-party direction (b) | Movement | Provision | Place of supply | Validation status |
|---|---|---|---|---|---|---|
| T1 | SEZ developer/unit | any | any | s.7(5)(b) + s.10 | Per s.10 rows below; always treated as **inter-state** (IGST) | provisional |
| T2 | Registered | Yes | any | s.10(1)(b) | Principal place of business of the third person | provisional |
| T3 | Registered | No | Yes | s.10(1)(a) | Where movement terminates for delivery | provisional |
| T4 | Registered | No | No (over the counter / pickup) | s.10(1)(c) | Location of goods at delivery to recipient | provisional |
| T5 | Unregistered | No | any | s.10(1)(ca), which expressly overrides (a) and (c) | Address of the recipient recorded on the invoice; where billing and delivery addresses differ, the **delivery address** recorded on the invoice (CBIC 2024 clarification); supplier's location if no address is recorded | provisional (starting hypothesis) |
| T6 | Unregistered | Yes | any | Interaction of (ca) and (b) **not settled** | — | **unresolved** → finalisation blocked |

- Intra-state (supplier state = place of supply and not SEZ) → CGST + SGST. Otherwise → IGST.
- Over-the-counter sales still capture registration status and (if given) the recipient address. The engine never assumes the shop's state.
- Row validation status is part of the versioned rule set (R7). A rule set containing `provisional` or `unresolved` rows cannot be released to production (R8).
- Installation-at-site, on-board-conveyance, export and services rules are out of V1.

**Statutory blocks vs. corrections:**
- **Composition scheme** entities issue a **Bill of Supply** (no tax charged, mandatory declaration text) instead of a tax invoice.
- A composition entity is **blocked** from inter-state outward supplies of goods, including any supply to an SEZ recipient. This block has **no override**: no permission, role or platform admin can bypass it.
- Users with `tax.supply_facts.correct` may correct a **factual input** (e.g. delivery state, recipient registration status or address) where the correction is permitted, with a mandatory reason and audit entry. The engine then re-runs in full, so every statutory block is evaluated on the corrected facts. Users can never enter a place of supply, provision or tax outcome directly.

### R7 — Versioned tax rules
- Tax rule logic is versioned with effective dates: `tax_rule_sets(jurisdiction, version, effective_from, effective_to, validation_status)`. The decision-table rows and their validation status belong to the version. Engine code registers one implementation per version (e.g. `in-gst/2023-10`).
- Tax rates are versioned too: `tax_class_rates(tax_class_id, rate, cess_rate, effective_from, effective_to)`.
- The rule set and rates are picked by the **supply/invoice date**, not today's date.
- Each invoice stores `tax_rule_version`, the decision-table row, the `tax_context` inputs and the computed components, so any invoice can be reproduced exactly under the rules in force when it was issued.
- A new rule version never changes existing documents.

### R8 — GST practitioner release gate (mandatory, Phase 11)
The tax engine can be built and tested before this review. NexusOS must **not claim GST compliance**, and the tax engine must not be released to production, until a GST practitioner has signed off:
- [ ] Tax calculations and rounding
- [ ] The R6 decision table: every row moved from `provisional` to `signed_off`, and row T6 resolved
- [ ] Composition-scheme restrictions
- [ ] Bill-to-ship-to and SEZ scenarios
- [ ] Invoice issuance timing per order type (R9), consolidated invoicing, partial dispatch and multi-order invoices (R10)
- [ ] Cancellation vs. credit-note paths by supply status (R3)
- [ ] Tax invoice, Bill of Supply and credit note formats and mandatory fields
- [ ] The automated GST scenario pack (doc 13), with the sign-off kept in `docs/compliance/`

### R9 — Invoice issuance timing
- The tax invoice trigger follows the **legal issuance point**, independent of the inventory deduction point. Under CGST Act s.31, a tax invoice for a supply involving movement of goods is issued before or at the time of removal; in other cases, before or at the time of delivery or making the goods available to the recipient.
- Each order type has two separate settings: `stock_deduction_point` (C2) and `invoice_issuance_point`.

| Order type | Stock deducted at (C2) | Invoice issued no later than |
|---|---|---|
| Retail | checkout | checkout |
| Delivery Challan (DC) | delivery confirmation | **dispatch (removal)** |
| COD | dispatch | dispatch (removal) |
| Pickup | handover | handover (goods made available) |
| Walk-in bulk | handover | handover |

- The **dispatch/handover transition is blocked** until the invoice is finalised (automatic finalisation runs as part of that transition, in the same transaction). This stops a DC order leaving the premises without its invoice.
- A delivery challan may accompany goods **in addition to** the invoice. Moving goods on a challan *instead of* an invoice is limited to the specific cases the rules allow; those are out of V1 unless the practitioner review confirms a needed case.
- Tenants can configure `invoice_issuance_point` only to an earlier point than the legal default, never a later one.

### R10 — Dispatches, partial dispatch and consolidated invoicing (Q1, approved)
A **dispatch** is one removal of goods: one or more order lines (possibly partial quantities) for one customer, leaving together. For order types whose issuance point is dispatch, **the invoice is built from the dispatch**, not from the order.

| Scenario | V1 behaviour |
|---|---|
| One order, one dispatch | One invoice |
| Several orders, same customer, same dispatch | One consolidated invoice |
| Several orders, different dispatches | Separate invoices |
| One order split over several dispatches (partial dispatch) | One invoice per dispatch, each for the quantities in that dispatch |
| Month-end invoice for goods dispatched earlier | **Not supported** in V1 unless a GST practitioner confirms a lawful arrangement for the specific workflow |
| Invoice before dispatch | Allowed only if the tenant configured an earlier issuance point (R9), or via audited early invoicing (A3) |
| Invoice after dispatch | **Not allowed** |

Rules:
1. **Same customer:** all orders in a dispatch/invoice belong to the same customer account and a compatible billing entity.
2. **Same issuing GST registration:** same issuing GSTIN, same place of supply and same tax treatment (e.g. not mixing a Bill of Supply with a tax invoice).
3. **Same dispatch:** a consolidated invoice covers exactly the lines of one dispatch operation.
4. **Traceability:** every invoice line stores its `order_id`, `order_item_id` and `dispatch_line_id`.
5. **No duplicate billing (quantity level):** each order line tracks `invoiced_qty`. Under the order-line lock, `invoiced_qty + new_qty ≤ qty` (CHECK constraint as a final guard). Discarded drafts and completed cancellations reduce `invoiced_qty` again.
6. **Atomic dispatch:** creating the dispatch, finalising its invoice, setting supply status and posting stock (for types that deduct at dispatch) happen in **one transaction**. If invoice finalisation fails, the dispatch fails.
7. **Partial dispatch:** only quantities included in the dispatch are invoiced. The rest of the order stays open with its reservation reduced accordingly.
8. **Separate histories:** cancellations, credit notes and stock movements keep their own records and audit trails and reference the dispatch and invoice lines they affect.

Effect on other rules:
- **Supply status (R3)** is tracked per dispatch. The order's `supply_status` is derived from its dispatches (adds `partially_supplied`). Cancelling an invoice is judged by the supply status of **its** dispatch.
- **Transfer (R3/R5):** an order with any dispatch, or with any active draft or finalised invoice line, cannot be transferred. Partial transfers remain out of V1.
- **Stock (C2):** DC stock is deducted when *the dispatch* is confirmed delivered, for that dispatch's quantities.
- ⚠️ The practitioner validates consolidated invoicing, partial dispatch and multi-order invoices as part of R8. No assumption that consolidation is valid in every situation.

## Out of V1 (explicit)

Full general ledger · SaaS subscription billing · offline selling · e-invoicing/e-way bill · SMS/WhatsApp · BOM/recipes · multi-currency · native mobile apps (PWA only) · marketplace/e-commerce integrations · payment gateway capture (payments are recorded, not processed).
