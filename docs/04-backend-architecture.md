# 04 — Backend Architecture

## Stack
Go 1.27 · Chi · pgx v5 (pgxpool) with hand-written SQL (sqlc dropped: no code generator or extra toolchain; queries live next to the service that owns them and are covered by integration tests) · a small allowlisted query builder for list endpoints · golang-migrate · go-redis v9 · Asynq · shopspring/decimal · go-playground/validator · log/slog · OpenTelemetry (added with monitoring, Phase 11) · Firebase Admin SDK (Phase 8). Libraries are added in the phase that first uses them.

## Layout

```
server/
  cmd/api/  cmd/worker/  cmd/scheduler/  cmd/migrate/
  internal/
    platform/        bootstrap: config, logger, otel, db pool, redis, http server, shutdown
    shared/          money, ids, clock, errors (AppError), pagination, sort allowlist, validation
    database/        tx manager (WithTenantTx, WithScopeTx), query builder
    middleware/      requestid, recover, logging, ratelimit, auth, tenant, branch, permission, idempotency
    auth/            tokens, password hashing (argon2id), OTP, sessions
    tenancy/         tenant context type + helpers (ctx keys)
    permissions/     permission catalogue, checker, cache
    events/          outbox writer, relay, event types
    modules/
      <module>/
        handler.go     HTTP: decode → validate → call service → encode. Thin.
        service.go     business rules, transactions, authorization of resource-level rules
        repo.go        data access (pgx + builder); only place SQL lives
        model.go       domain types
        events.go      event payloads emitted by this module
        routes.go      route registration with permission requirements
        *_test.go
  migrations/        NNNNNN_name.up.sql / .down.sql
  (no generated query code: SQL is written in the module)
  api/openapi.yaml
  tests/             integration + tenant isolation suites
```

## Layer rules
1. **Handler** never touches the DB or contains business rules.
2. **Service** owns the transaction boundary: `tx.WithTenantTx(ctx, func(q *Queries) error {...})`.
3. **Repo** functions accept a `DBTX` (pool or tx) so services compose multiple repos in one tx.
4. Modules talk to each other **through service interfaces** declared by the consumer (ports), injected at bootstrap. No module imports another's repo. See doc 11 for allowed edges.
5. No package-level globals for state; everything injected via constructors in `cmd/*/main.go`.

## Transactions & tenant context
```go
func (m *TxManager) WithTenantTx(ctx context.Context, fn func(q *db.Queries) error) error
// BEGIN
// SET LOCAL app.tenant_id = '<uuid from ctx>'      -- drives RLS
// SET LOCAL app.user_id   = '<uuid>'                -- for audit triggers
// fn(...)
// COMMIT / ROLLBACK
```
The tenant ID comes only from the authenticated context (doc 06). Repos still add `WHERE tenant_id = $1` explicitly — RLS is the safety net, not the primary filter.

## Errors
`shared/errors.AppError{Kind, Code, Message, Details, Cause}`. Kinds: Validation(422), Authentication(401), Authorization(403), NotFound(404), Conflict(409), RateLimit(429), Timeout(408/504), ExternalService(502), Unavailable(503), Internal(500). A single `respond.Error` maps Kind → status and writes the envelope from the PRD with `request_id`. `Cause` is logged, never serialised. pgx errors are translated: unique violation → Conflict, FK violation → Validation, serialization failure → retried up to 3× then Conflict.

## Validation
Request DTOs validated with `validator` tags + explicit business validation in services. Field errors returned as `details.fields: {name: message}`.

## Money & quantity
`shared/money.Amount` wraps `decimal.Decimal`; JSON marshals as string. Rounding helpers implement A9. Tax module returns per-line tax components; totals are always recomputed server-side — client totals are ignored except to detect mismatch (`409 PRICE_CHANGED`).

## Number series (R2)
`numberseries.Next(ctx, tx, entityID, docKind, fyID)` → `UPDATE number_series SET next_value = next_value + 1 ... RETURNING` inside the **finalisation** tx. It's called only at finalisation (drafts use a random `draft_ref`). The row lock is held until commit, so concurrent finalisations serialise. A rollback also rolls back the counter, so no gaps. To keep that lock short, finalisation does all validation and totals *before* allocating the number, which is the last step before commit.

## State machines
Orders, invoices, quotations, transfers and deliveries use explicit transition tables in code:
```go
var orderTransitions = map[Status][]Status{ Draft: {Confirmed, Cancelled}, Confirmed: {Preparing, Cancelled}, ... }
```
Each transition has a permission and optional side-effects (stock posting per C2, reservation, notifications). Transition attempts not in the table → `409 INVALID_TRANSITION`.

## Stock posting (C2) and reservations (R1)
The inventory service is the only writer of stock state:
- `inventory.Post(ctx, tx, []Movement)` inserts `stock_movements`, updates `stock_balances.on_hand` under row locks (sorted by branch, variant), applies the negative-stock policy (A2) and reservation enforcement (A1), and marks the order's matching reservations `consumed` (decrementing `reserved`). Called by retail checkout, delivery confirmation (DC), dispatch (COD), handover (Pickup/Walk-in), returns, adjustments, stock transfers and production.
- `inventory.Reserve(ctx, tx, orderID, lines)` upserts the one active reservation per order line (partial unique index) and adjusts `reserved` by the difference, so re-running it is safe.
- `inventory.Release(ctx, tx, orderID, reason)` releases all active reservations for an order (cancel, transfer, expiry).
- `inventory.MoveReservations(ctx, tx, orderID, fromBranch, toBranch)` = Release + Reserve in the caller's transaction, used by transfer acceptance (R5).
- `expires_at` is set by `Reserve` from `required_by_at + grace`, or `confirmed_at + fallback` when there's no required-by time. The orders service calls `inventory.RescheduleExpiry` in the same transaction whenever `required_by_at` changes.
- Scheduler job `inventory:expire-reservations` (every 15 min) selects `status='active' AND expires_at <= now()` with `FOR UPDATE SKIP LOCKED` in batches, and in one transaction per batch sets `expired`, `released_at`, `released_reason`, decrements `reserved`, writes audit and outbox (order owner notification). Re-running it is safe because released rows no longer match. It never changes the order's status.

## Tax engine (C5, A10, R6)
```go
type TaxEngine interface {
    PlaceOfSupply(in SupplyContext) (PlaceOfSupply, error)       // state + rule applied
    Compute(in TaxInput) (TaxResult, error)                      // per-line components + document kind
}
```
Engines register by **jurisdiction + rule version** (`in-gst/2023-10`), and the registry picks the version whose effective window contains the supply date (R7). Rates come from `tax_class_rates` for the same date. The GST engine:
1. Takes the supplier state from the GSTIN of the registration making the supply (branch → entity mapping).
2. Determines place of supply by evaluating the R6 **decision table** (data rows in the rule-set version, each with conditions, provision and outcome), and returns the matched row and provision. No match, or a match on an `unresolved` row → `422 TAX_RULE_UNRESOLVED`, which blocks finalisation. It never falls back to a default clause.
3. Chooses CGST+SGST or IGST (SEZ recipients are always inter-state).
4. Returns `doc_kind = bill_of_supply` with zero tax for composition entities.
5. Evaluates **statutory blocks last**, after all inputs are final (for example composition + inter-state goods, which includes SEZ). A block is a hard `422 TAX_STATUTORY_BLOCK` with no override path in code.

Inputs (`tax_context`), rule version, place of supply and components are **snapshotted** onto order and invoice lines, so any invoice can be reproduced later. `tax.supply_facts.correct` lets a user change **input facts** only, with a reason and an audit entry. The engine then re-runs in full, so blocks still apply. There is no API that accepts a place of supply or tax amount directly.

**As built (Phase 3D):**
- **Layout.** The engine is the pure package `internal/modules/taxes/gst`: `Decide` and `Compute` take a rule set and facts and never touch the database. The `taxes` service gathers the facts and rates and keeps the registry (`version → engine`).
- **Missing engine.** If a stored version has no registered engine, the result is `TAX_RULE_UNRESOLVED`. This never falls back to another version.
- **Endpoints.** `POST /tax/evaluate` returns the snapshot a document will store: facts after defaults, rule version, rows, provisions and components. It reads only. `GET /tax/rule-sets` exposes the table for transparency.
- **Release gate (R8).** With `APP_ENV=production` the service refuses a rule set that is not fully signed off: `503 TAX_RULES_NOT_RELEASED`. Staging runs provisional rules so the practitioner can review real output.
- **Supplier with no registration state.** An unregistered supplier's state is the branch's state. If the branch has no state, the request fails with a validation error.
- **Not built yet.** Order and invoice snapshots, `tax.supply_facts.correct`, issuance timing, consolidation and cancellation arrive with the billing phases (5–7).

## Order invoicing guard (A3, R2, R3, R9, R10)
- `invoices.CreateForLines(ctx, tx, lines []InvoiceLineRequest)` is the single entry point. Each request names an `order_item_id`, a quantity and (for dispatch-based invoices) a `dispatch_line_id`. It locks the order lines `FOR UPDATE` (sorted by ID), checks `invoiced_qty + qty ≤ qty` per line (the CHECK constraint is the final guard), increments `invoiced_qty`, inserts the draft invoice and lines with full traceability (order, order line, dispatch line), and records an audit entry with the reason for early invoices (`is_early`). Line prices and taxes are **copied** from the order line snapshots, never re-resolved.
- **Dispatch (R9, R10):** `dispatch.Create` runs in one transaction: lock the order lines → validate that all lines share customer, billing entity, issuing GSTIN, place of supply and tax treatment → insert `dispatches` + `dispatch_lines` (partial quantities allowed) → `invoices.CreateForLines` for exactly those quantities → `invoices.Finalise` → set dispatch `in_transit` → post stock if the order type deducts at dispatch → reduce reservations by the dispatched quantities → audit + outbox. Any failure (e.g. `TAX_RULE_UNRESOLVED`, `TAX_STATUTORY_BLOCK`, credit limit, over-dispatch) rolls back everything, so goods can't be recorded as removed without an invoice.
- **Handover / checkout** follow the same pattern at their issuance point.
- **No invoice after dispatch:** the API offers no way to invoice dispatched quantities except through their dispatch. Invoicing a dispatched-but-uninvoiced line is impossible by construction because both are created together.
- `invoices.Discard` (draft only): status `discarded`, discard fields set, links deactivated, `invoiced_qty` reduced, audit.
- `invoices.Cancel` runs the cancellation workflow and decides the path from the **`supply_status` of the dispatch(es) the invoice covers** (never from stock deduction): all not supplied → cancellation proceeds (approval if the tenant requires it, period must not be locked); any `supplied` → rejected with `USE_CREDIT_NOTE`; any `in_transit` / `delivery_failed` / `uncertain` → record set to `review_required`. A reviewer (`invoices.invoice.cancel_review`) confirms the supply facts, which re-runs the decision. On completion, in one transaction: AR reversal, `cancelled`, links deactivated, `invoiced_qty` reduced, cancellation record `completed`, audit.
- Credit notes and inventory reversals are separate services (`creditnotes`, `inventory.Post` with return movements) and reference the dispatch and invoice lines they affect. Cancellation never posts stock.
- Invoice status columns are written only by these service functions. There is no generic status-update endpoint.
- **Transfer eligibility** (`transfers.CheckEligible`, called under the order lock) requires: no dispatches, `supply_status = not_supplied`, no stock posted, and `invoiced_qty = 0` on every line. `invoiced_qty` goes back down only via discard or a *completed* cancellation, so changing a status alone never unlocks a transfer (R3).
- **Supply status** is set per dispatch only by delivery/handover transitions (dispatch → `in_transit`, delivered → `supplied`, failed attempt → `delivery_failed`) or by a user with `orders.supply_status.set_uncertain`; each change is audited. The order's status is derived from its dispatches.

## Audit
`audit.Record(ctx, tx, Action{Entity, EntityID, Action, Before, After, Reason})` in the same tx. Actor (user / platform_support / system job) from context. Append-only table; the app DB role has no UPDATE/DELETE on it.

## Jobs
Asynq task types are namespaced `module:action` (e.g. `import:products`, `report:export`, `notify:fcm`). Handlers are idempotent, carry tenant context, and use the same services as HTTP. Retries with backoff; dead-letter visible to platform ops.

**As built (Phase 3E, imports/exports):** tasks `import:validate`, `import:commit`, `export:run` on the `bulk` queue, payload `{tenant_id, user_id, job_id}`, Asynq task ID `type:job_id` (a duplicate enqueue is a no-op), 3 retries, 30-minute timeout. The worker connects with a tenant app-role login (`TENANT_DATABASE_URL`, required) and runs each task inside `WithTenantTx` as the requesting user, so RLS and audit are the same as over HTTP. The caller's visibility (cost prices, approval) is captured when the job is created. A task that fails its last retry marks the job `failed` with a message, so nothing stays "running". Validation stores each row with its errors and intended action; commit re-parses and re-matches each still-`valid` row in batches of 200, so it is safe to resume after a crash. Commit modes: `skip_duplicates` or `update_existing` (needs the update permission; empty cells keep the existing value). The spreadsheet code (`internal/shared/sheet`) is standard library only: CSV/XLSX read and write with size limits, and formula-injection escaping that round-trips.

## Shutdown
SIGTERM → stop accepting → close SSE streams with a `retry:` hint → drain in-flight requests (30s) → stop Asynq server gracefully → close pools.

## OpenAPI
`api/openapi.yaml` is hand-maintained and the contract source of truth; CI validates it and checks that every registered route is documented (route list dumped from Chi vs spec paths). Frontend types are generated from it.
