# 13 — Testing Strategy

## Pyramid

| Level | Tool | What | Runs |
|---|---|---|---|
| Unit (Go) | `go test` | Money/rounding, tax engine, price resolution, state machines, permission evaluation, validators | Every push |
| Unit (Web) | Vitest | `model/` helpers (cart totals, filters ↔ URL), hooks, Zod schemas | Every push |
| Component | Vitest + Testing Library + MSW | Forms, tables (sorting/pagination), search palette keyboard nav, error boundaries, theme persistence, wizard steps | Every push |
| Integration (Go) | `-tags=integration`, real Postgres + Redis (compose locally, service containers in CI), throwaway DB per run | Repos, services, transactions, RLS, outbox, idempotency, jobs | Every push |
| Isolation suite | Go, generated from route table | Cross-tenant/branch access on every endpoint | Every push, **blocking** |
| Concurrency | Go, parallel goroutines against real PG | Checkout same SKU, number series, transfers, allocation, OTP verify double-submit | Every push |
| Contract | openapi lint + route/spec diff + Zod parse in tests | API ↔ spec ↔ frontend types | Every push |
| E2E | Playwright against docker compose | The 20 PRD workflows | PR to main + nightly |
| Load | k6 | NFR latency targets | Before release |
| Accessibility | axe-playwright + manual keyboard pass | Core flows | Phase exit + release |

## Test data
- Go factories (`tests/factory`) build tenants with branches, users with roles, products, customers.
- Each integration test runs in its own schema/database created from a template DB (fast reset).
- No shared mutable fixtures between tests.

## Critical invariants (property/assertion tests)
1. `stock_balances.on_hand == Σ stock_movements.qty` per (tenant, branch, variant).
2. `stock_balances.reserved == Σ active stock_reservations.qty`, and at most one active reservation per order line.
3. `customer_balances.balance == Σ(debit − credit)` from ledger.
4. `Σ allocations(invoice) ≤ invoice.grand_total`; `Σ allocations(payment) ≤ payment.amount`.
5. Finalised invoice numbers per series are unique, sequential and never reused (including after cancellation); drafts consume no number.
6. Per order line: Σ dispatch_lines.qty ≤ qty and invoiced_qty = Σ active invoice line qty ≤ qty (no duplicate billing, R10).
7. At most one `requested` transfer per order; an invoiced or stock-posted order can't be transferred.
8. After transfer acceptance, the order has active reservations only at the destination branch.
9. Order/invoice line prices don't change when price lists are edited afterwards.
10. Every finalised financial document has an audit row.

## GST scenario pack (release requirement, R8)
An automated, table-driven suite in `server/internal/modules/taxes/gst/scenarios_test.go`, with each case also exported as a readable sheet for the practitioner in `docs/compliance/`. Each case lists facts, expected decision-table row, provision, place of supply, tax split and document kind. Minimum coverage:

| Area | Cases |
|---|---|
| Registered recipient | intra-state delivery, inter-state delivery, over the counter (no movement) |
| Unregistered recipient | with address in-state / out-of-state, billing ≠ delivery address, no address recorded, over the counter |
| Bill-to-ship-to | registered third party in-state / out-of-state; unregistered combination → `TAX_RULE_UNRESOLVED` until resolved |
| SEZ | same-state SEZ recipient → IGST; composition supplier to SEZ → blocked |
| Composition dealer | intra-state → Bill of Supply, no tax; inter-state → blocked with no override; fact correction still blocked |
| Issuance timing | each order type issues no later than its R9 point; no invoice after dispatch |
| Consolidation & partial dispatch | two orders, same customer + same dispatch → one invoice; different GSTIN / place of supply / tax treatment → dispatch rejected; partial dispatch invoices only dispatched qty; second dispatch of the rest → second invoice; over-dispatch rejected |
| Cancellation | before supply → cancelled; after supply → credit note; uncertain → review |
| Reproducibility | invoice re-computed under its stored rule version gives identical results |

## Rule-specific test cases
- **R2 concurrency:** 100 parallel finalisations on one series → numbers 1..100 with no gaps or duplicates; a finalisation forced to fail mid-transaction leaves no gap.
- **R1 reservations:** expiry releases only the reservation (order unchanged); running the job twice or concurrently releases once; changing required-by time recalculates expiry; no-required-by orders get the fallback expiry; with enforcement off, a sale consuming reserved stock succeeds.
- **R2/R3 invoice lifecycle:** drafts have no number; discard keeps the record and unlocks transfer; finalised blocks transfer; setting status to `cancelled` without a completed cancellation record does not unlock transfer; cancellation is rejected after stock is posted; no invalid transitions (e.g. discarded → finalised).
- **R4 pricing:** every precedence level; overlapping windows in the same level and scope rejected; customer-price overlapping a group price allowed and wins; price-list tie-break (priority → latest effective_from → sequence); window boundary dates; editing a price list leaves existing order and invoice lines unchanged; invoice lines equal order line snapshots.
- **R5 transfers:** concurrent accept + order cancel → one wins and state stays consistent; accept fails at the destination under reservation enforcement → full rollback.
- **R6 GST:** table-driven cases for over-the-counter registered and unregistered (with and without address), delivery in-state and out-of-state, bill-to-ship-to, SEZ in the same state, composition entity (Bill of Supply; inter-state and SEZ blocked); fact correction re-runs the engine and still blocks; no endpoint accepts a place of supply directly.
- **R3 cancellation by supply status:** not_supplied → cancellation completes; supplied → `USE_CREDIT_NOTE`; in_transit / delivery_failed / uncertain → `review_required`; stock deducted but not supplied doesn't block cancellation by itself, and supplied without stock deduction does block it.
- **R10 dispatch:** concurrent dispatches of the same order line never exceed its quantity; dispatch with a failing invoice rolls back dispatch, stock and reservations; every invoice line traces to order, order line and dispatch line.
- **R9 issuance timing:** DC dispatch is blocked without a finalisable invoice and finalises it in the same transaction; failed finalisation rolls back the dispatch; consolidation rejects orders past their issuance point; tenants can't set a later issuance point.
- **R7 versioning:** an invoice dated under rule version N reproduces the same tax after version N+1 is added; rates picked by supply date.

## Specific required tests (from PRD §28)
Auth (login, lockout, refresh rotation + reuse, logout cleanup) · tenant isolation · RBAC (each sensitive permission) · onboarding progress & resume & idempotent re-complete · invitations (expiry, revoke, email mismatch, escalation) · branch access · order lifecycle transitions (valid + invalid) · transfer concurrency · inventory movements per order type (C2) · invoice finalisation · payment allocation · rounding & GST split · SSE reconnection & replay · notification dedupe · background job tenant context.

## CI gates
PR cannot merge unless: lint, typecheck, unit, integration, isolation suite, contract checks pass; coverage on `internal/modules/*/service.go` ≥ 70% (raised over time, not chased for its own sake).

## Rule
No feature is reported complete without its tests running green in CI. Test output is quoted in phase summaries.
