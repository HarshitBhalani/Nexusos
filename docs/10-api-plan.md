# 10 — API Structure & Endpoint Plan

## Conventions
- Base: `/api/v1`. JSON, `snake_case` fields. UUIDs as strings. Money/qty as decimal strings. Timestamps RFC 3339 UTC; business dates `YYYY-MM-DD`.
- Success envelope: `{ "success": true, "data": ..., "meta": { pagination } }`.
- Error envelope (PRD): `{ "success": false, "error": { "code", "message", "details", "request_id" } }`.
- Headers in: `Authorization: Bearer`, `X-Request-ID` (optional, generated if absent), `X-Branch-ID` (hint), `Idempotency-Key` (critical POSTs), `If-Match` (version).
- Headers out: `X-Request-ID`, `ETag` on versioned resources, `Retry-After` on 429/503.

### Lists
`GET /orders?page=1&page_size=25&sort=-required_by_at,number&status=confirmed,preparing&branch_id=...&date_from=...&date_to=...&q=...`
- `page_size` max 100. Response `meta: {page, page_size, total, total_pages}`.
- Cursor mode for feeds/selectors: `?cursor=...&limit=...` → `meta: {next_cursor}`; cursor = opaque base64 of (sort key, id).
- `sort` fields validated against a per-endpoint allowlist mapping API names → SQL columns. Unknown field → 422. Always a final `id` tie-breaker for stable ordering.

### Actions
State changes are explicit action endpoints, not generic PATCH of `status`:
`POST /orders/{id}/confirm`, `/cancel`, `/dispatch`, `/deliver`, `/handover`.

## Endpoint catalogue (V1)

**Auth (public / session)**
`POST /auth/register` · `POST /auth/register/verify` · `POST /auth/register/resend` · `POST /auth/login` · `POST /auth/refresh` · `POST /auth/logout` · `POST /auth/password/forgot` · `POST /auth/password/reset` · `POST /auth/switch-tenant` · `POST /invitations/preview` · `POST /invitations/accept` · `POST /invitations/join` (token in the body, never the URL)

**Me**
`GET /me` (user + memberships) · `GET /me/permissions` · `GET /me/branches` (branches you can work in; `?all=true` lists every active branch with an `accessible` flag, for naming a transfer destination; added in 5D) · `GET|PUT /me/preferences` · `GET|PUT /me/menu/{workspace}` · `DELETE /me/menu/{workspace}` (reset) · `GET|PUT /me/tables/{table_key}` · `GET /me/sessions` · `DELETE /me/sessions/{id}` · `PUT /me/password` · `GET /me/tours` · `PUT /me/tours/{tour_key}`

**Onboarding**
`GET /onboarding` · `PUT /onboarding/steps/{key}/draft` · `POST /onboarding/steps/{key}/complete` · `POST /onboarding/steps/{key}/skip` · `POST /onboarding/complete` · `GET /onboarding/checklist`

**Tenant & org**
`GET|PUT /tenant` · `GET|PUT /tenant/settings` · `CRUD /business-entities` · `CRUD /branches` · `POST /branches/{id}/archive`

**Team & roles**
`GET /team/members` · `PATCH /team/members/{id}` · `POST /team/members/{id}/suspend|activate|remove` · `POST /team/members/direct` (deferred) · `CRUD /team/invitations` · `POST /team/invitations/{id}/resend|revoke` · `CRUD /roles` · `GET /permissions/catalogue`

**Master data**
`CRUD /categories|brands|units|tax-classes` · `CRUD /products` (+ `/products/{id}/variants`) · `POST /products/{id}/archive` · `GET /products/lookup?barcode=` · `CRUD /customers` (list filters: `type`, `group_id`, `price_group_id`, `approval_status`, `gst_registration`, `status`) · `POST /customers/{id}/approve|reject|archive` · `GET /customers/{id}/ledger|orders|invoices|payments` · `CRUD /customer-groups` · `CRUD /price-lists|price-groups` · `PUT /customers/{id}/prices` · `POST /pricing/resolve` (batch: customer, branch, variants → prices + source) · `POST /pricing/bulk-update`

**Imports / exports / files**
`GET /imports/templates/{kind}?format=csv|xlsx` · `GET|POST /imports` · `GET /imports/{id}` · `GET /imports/{id}/rows?status=error` · `POST /imports/{id}/commit {mode: skip_duplicates|update_existing}` · `GET|POST /exports` · `GET /exports/{id}` (download link when completed) · `POST /files/upload-url` · `PUT /files/content/{token}` (signed, no bearer) · `POST /files/{id}/confirm` · `GET /files/{id}/download-url` · `GET /files/content/{token}` (signed) · `GET|POST /products/{id}/images` · `PUT /products/{id}/images/order` · `DELETE /products/{id}/images/{imageId}`. Import and export jobs are private to the user who started them; kinds: `products`, `customers`, `price_list_items`.

**Inventory**
`GET /inventory/stock?branch_id` (`low_stock=true` for low stock) · `GET /inventory/variants/{id}/stock` · `GET /inventory/movements?branch_id` · `PUT /inventory/reorder-levels` · `GET|POST /stock-documents` · `GET|PATCH|DELETE /stock-documents/{id}` (opening, adjustment, damage, production, transfer, request) · `POST /stock-documents/{id}/post|dispatch|receive|submit|cancel|fulfil|reject` (as built in 5A)

**Retail**
`POST /pos/sessions/open` · `POST /pos/sessions/{id}/close` · `POST /retail/sales` (checkout, idempotent) · `GET /retail/sales` · `POST /retail/sales/{id}/void` · `POST /retail/sales/{id}/refund` · `GET /retail/counter-board` · `POST /orders/{id}/fulfilment/{preparing|ready|handed_over}`

**Orders & quotations**
`CRUD /orders` (draft edit) · `POST /orders/{id}/confirm|start|ready|handover|complete|cancel` · `GET /orders/board` · `POST /orders/bulk-action` · `GET /order-types` · `CRUD /quotations` · `POST /quotations/{id}/send|approve|reject|convert`

**As built (6A):** Retail stays invoice-at-checkout (POS); `orders` covers the bulk channel only. Endpoints: `GET|POST /order-types`, `PATCH /order-types/{id}`, `GET|POST /orders` (filters: `status`, `branch_id`, `customer_id`, `order_type_id`, `from`, `to`, `late`, `created_by=me`, `q`), `POST /orders/quote`, `GET|PATCH|DELETE /orders/{id}` (hard delete on drafts only, A19), `POST /orders/{id}/confirm|start|ready|cancel`. `PATCH /tenant` and `POST|PATCH /branches` expose `reservation_enforcement` (plus `reservation_grace_hours` and `reservation_fallback_hours` on tenant settings). New error codes: `DUPLICATE_ORDER_TYPE`, `ORDER_LOCKED`, `LINE_IN_USE`, `INSUFFICIENT_AVAILABLE_STOCK` (also on POS checkout and stock documents).

**As built (6B):** `GET|POST /quotations` (filters: `status`, `branch_id`, `customer_id`, `from`, `to`, `created_by=me`, `q`), `POST /quotations/quote`, `GET|PATCH|DELETE /quotations/{id}` (hard delete on drafts only, A19), `POST /quotations/{id}/send|approve|reject|convert` (`convert` creates a draft order carrying the quotation's R4 price snapshots). New code: `QUOTATION_EXPIRED`.

**As built (6C):** `GET|POST /orders/{id}/transfers`, `GET /transfers` (`direction=incoming|outgoing`, `status`, `branch_id`, `order_id`, `q`), `GET /transfers/{id}`, `POST /transfers/{id}/accept|reject|cancel`. New codes: `TRANSFER_ALREADY_PENDING`, `TRANSFER_NOT_ELIGIBLE`.

**As built (6D):** `GET|POST /dispatches` (idempotent; supports partial and same-customer consolidated dispatch), `GET /dispatches/{id}`, `POST /dispatches/{id}/deliver`, `POST /orders/{id}/handover` (idempotent; walk-ins require full `payments`), `POST /orders/{id}/supply-status` (`uncertain`), `POST /invoices/early` (idempotent; reason required). `POST /order-types` accepts `invoice_issuance_point` (`order_confirm` or legal default). New codes: `OVER_DISPATCH`, `OVER_INVOICED`, `CONSOLIDATION_MISMATCH`.

**As built (6E):** `GET|POST /drivers`, `PATCH /drivers/{id}` · `GET|POST /delivery-runs` (idempotent), `GET /delivery-runs/{id}`, `GET /delivery-runs/{id}/sheet`, `POST /delivery-runs/{id}/stops` · `GET /deliveries/mine` (driver sees only own stops) · `POST /delivery-stops/{id}/out`, `POST /delivery-stops/{id}/delivered` (idempotent; proof/signature file ids, COD collection, returns), `POST /delivery-stops/{id}/failed` (`reason` required, returns/damaged). New codes: `DUPLICATE_DRIVER`, `DISPATCH_ALREADY_ASSIGNED`.

**Transfers**
`POST /orders/{id}/transfers` · `GET /transfers?direction=incoming|outgoing` · `POST /transfers/{id}/accept|reject|cancel`

**Delivery**
`POST /dispatches` (one or more order lines with quantities, same customer; creates + finalises the invoice atomically, R10; Idempotency-Key) · `GET /dispatches` · `GET /dispatches/{id}` · `CRUD /drivers` · `CRUD /delivery-runs` · `POST /delivery-runs/{id}/stops` · `GET /deliveries/mine` · `POST /delivery-stops/{id}/out|delivered|failed` (+ proof file ids, COD collected, returns) · `GET /delivery-runs/{id}/sheet`

**Billing**
**As built (5B):** `GET /payment-modes` (any member) · `POST /payment-modes` · `PATCH /payment-modes/{id}` · `POST /pos/quote` · `POST /pos/checkout` (idempotent; retail invoices are created here, finalised) · `GET /invoices` · `GET /invoices/{id}` · `GET /payments` · `GET /payments/{id}` · `POST /payments` (receipt with allocations; idempotent) · `GET /customers/{id}/account` · `GET /customers/{id}/ledger`. New codes: `PAYMENT_INCOMPLETE`, `PAYMENT_EXCEEDS_TOTAL`, `CUSTOMER_NOT_APPROVED`, `OPENING_BALANCE_LOCKED`, `RANGE_TOO_LARGE`.

**As built (5C):** `POST /pos/sessions` · `GET /pos/sessions` · `GET /pos/sessions/current?branch_id` · `GET /pos/sessions/{id}` · `POST /pos/sessions/{id}/close` · `GET /pos/counter-board?branch_id` · `POST /invoices/{id}/counter-status` · `POST /invoices/{id}/credit-notes` (idempotent) · `GET /credit-notes` · `GET /credit-notes/{id}` · `GET /invoices?created_by=me&pos_session_id=`. Sale lines take `unit_price` (override), `discount_amount` or `discount_percent`; checkout takes `send_to_counter`. New codes: `POS_SESSION_REQUIRED`, `POS_SESSION_ALREADY_OPEN`, `REFUND_REQUIRED`, `REFUND_EXCEEDS_CREDIT`. A credit note can take `refund_rest_to` (a payment mode) instead of `refunds` to pay back exactly what is due (5E).

`CRUD /invoices` (draft) · `POST /invoices/early` (order lines + quantities, before the issuance point; reason required) · invoices at the issuance point are created by dispatch/handover/checkout, not by a separate endpoint · `POST /invoices/{id}/finalise|discard|cancel` · `POST /invoice-cancellations/{id}/approve|reject|review` · `GET /invoices/{id}/pdf` · `CRUD /credit-notes` · `POST /credit-notes/{id}/finalise` · `CRUD /payment-modes` · `CRUD /payments` · `POST /payments/{id}/allocate` · `POST /payments/{id}/cancel` · `POST /refunds` · `POST /payments/reconcile`

**As built (7A):** `POST /invoices` (create draft bulk invoice from confirmed orders, R2/R4/R10) · `PATCH /invoices/{id}` (edit draft `due_date`/`notes`) · `POST /invoices/{id}/finalise` (idempotent; assigns `INV` number, credit/approval checks, posts AR debit) · `POST /invoices/{id}/discard` (marks `discarded`, releases `invoiced_qty`) · `POST /invoices/{id}/cancel` (requests cancellation; enters `review_required` for retail or supplied/dispatched invoices, else `requested`) · `GET /invoice-cancellations` · `GET /invoice-cancellations/{id}` · `POST /invoice-cancellations/{id}/review` (supply-fact confirmation `review_required` → `requested`) · `POST /invoice-cancellations/{id}/approve` (`cancelled` + `invoice_reversal` AR credit + releases `invoiced_qty`) · `POST /invoice-cancellations/{id}/reject`. Permissions: `billing.invoice.manage`, `billing.invoice.cancel` (sensitive), `billing.invoice.review` (sensitive). Codes: `CUSTOMER_REQUIRED`, `INVOICE_HAS_SETTLEMENTS`, `CANCELLATION_EXISTS`, `REVIEW_REQUIRED`.

**As built (7B):** `GET /payments` adds `?status=` filter · `POST /payments/{id}/allocate` (apply unallocated receipt amount to finalised invoices) · `POST /payments/{id}/cancel` (reverses active allocations on invoices + posts `payment_reversal` AR debit; blocks reconciled/POS/refunded) · `POST /payments/reconcile` (batch statement reconcile) · `GET|POST /refunds` (`POST` idempotent standalone refund against unallocated receipt or customer advance credit) · `GET /refunds/{id}` · `GET /receivables/ageing` · `GET /customers/{id}/ageing`. Permissions: `billing.payment.cancel` (sensitive), `billing.payment.reconcile` (sensitive), `billing.refund.create` (sensitive). Codes: `EXCEEDS_UNALLOCATED`, `PAYMENT_RECONCILED`, `PAYMENT_HAS_REFUNDS`, `REFUND_EXCEEDS_UNALLOCATED`.

**Finance**
`CRUD /financial-years` · `POST /periods/{id}/lock|reopen` · `POST /financial-years/{id}/close` (async job) · `GET /financial-years/{id}/closing-report`

**As built (8A):** `GET|POST /financial-years` · `GET|PATCH /financial-years/{id}` · `POST /financial-years/{id}/generate-periods` · `POST /financial-years/{id}/close` (`202` async Asynq `finance:fy_close`, idempotent) · `POST /financial-years/{id}/reopen` · `GET /financial-years/{id}/closing-report` (snapshot or live preview) · `POST /periods/{id}/lock` · `POST /periods/{id}/reopen`. Permissions: `finance.period.view`, `finance.period.lock` (sensitive), `finance.period.reopen` (sensitive), `finance.fy.close` (sensitive). Codes: `PERIOD_LOCKED`, `OVERLAPPING_PERIOD`, `FINANCIAL_YEAR_CLOSED`.

**Reports**
`GET /reports` (catalogue filtered by permission) · `GET /reports/{key}?filters` (paginated + totals) · `POST /reports/{key}/export {format: xlsx|pdf}` → export job

**As built (8B):** `GET /reports` (permission-filtered catalogue across `sales`, `gst`, `receivables`, `inventory`, `orders`) · `GET /reports/{key}` (supports 8 V1 reports: `sales_register`, `sales_by_product`, `gst_sales_summary`, `gst_hsn_summary`, `collections_register`, `customer_outstanding`, `stock_valuation`, `order_fulfilment` with branch scoping, sorting, pagination and full-set totals) · `POST /reports/{key}/export` (`csv`/`xlsx`, queues `export_jobs` `kind='report'` through `dataio` Asynq worker with `Caller` permissions & branch scope). Permissions: `reports.sales.view`, `reports.gst.view`, `reports.receivables.view`, `reports.inventory.view`, `reports.report.export`.

**Notifications & realtime**
`GET /notifications` (cursor) · `GET /notifications/unread-count` · `POST /notifications/{id}/read|archive` · `POST /notifications/read-all` · `GET|PUT /notifications/preferences` · `POST /notifications/devices` · `DELETE /notifications/devices/{token}` · `GET /events/stream` (SSE)

**As built (9A):** All endpoints above implemented under user self-service inside active tenant scope; `GET /events/stream` runs via `httpserver.StreamModule` (no per-request timeout deadline) with `Last-Event-ID` / `last_event_id` replay, Redis Pub/Sub live fan-out across API replicas, heartbeats, outbox dispatcher job (`events:outbox_dispatch`), and FCM HTTP v1 push sender with automatic invalid-token revocation.

**Search**
`GET /search?q=&types=` · `GET /search/recent` · `POST /search/recent` · `DELETE /search/recent/{id}` · `DELETE /search/recent`

**As built (9B):** Read-only permission- and branch-scoped search across `customers`, `products`, `orders`, `invoices`, `payments`, `team`, and `branches`, with per-user `recent_searches` upsert (`max 20` retained).

**Printing**
`CRUD /print-templates` · `POST /print-templates/{id}/duplicate|set-default` · `GET /print-templates/{id}/versions` · `GET /print/render/{doc_type}/{id}?template=` (HTML) · `GET /print/pdf/{doc_type}/{id}`

**As built (9C):** Permissions `printing.template.view`, `printing.template.manage`; 8 default templates seeded on tenant registration (`seed_print_templates`); HTML renderer via `html/template` with `@page` sizing (`a4p`, `a4l`, `t58`, `t80`), and server PDF via `ChromiumRenderer` (`CHROME_BIN` / auto-detected Chrome/Edge headless `--print-to-pdf`). Document rendering/PDF checks the document's own view/branch permission.

**Audit**
`GET /audit-logs?entity_type=&entity_id=&actor=&from=&to=`

**As built (10A):** `GET /audit-logs` (`audit.log.view`, tenant-scoped with `entity_type`, `entity_id`, `actor`, `actor_id`, `actor_type`, `action`, `from`, `to`, `q`, pagination).

**Platform (platform admins only)**
`GET /platform/tenants` · `GET /platform/tenants/{id}` · `POST /platform/tenants/{id}/suspend|resume` · `GET /platform/onboarding` · `POST /platform/support-access` (request) · tenant-side `POST /support-access/{id}/approve|revoke` · `GET /platform/health`

**As built (10A):** Platform routes require active `users.is_platform_admin` (`GET /platform/tenants`, `GET /platform/tenants/{id}`, `POST /platform/tenants/{id}/suspend|resume`, `GET /platform/onboarding`, `GET|POST /platform/support-access`, `GET /platform/audit-logs`, `GET /platform/tenants/{id}/audit-logs`, `GET /platform/health`), plus tenant-side `GET /support-access`, `POST /support-access/{id}/approve|reject|revoke` (`tenant.settings.*`). Support requests require a live approved non-expired `support_access_grants` row (`X-Support-Grant-ID` for tenant endpoints or `/platform/tenants/{id}/audit-logs`), block mutations on `scope='read'`, and log `actor_type='platform_support'` in `audit_logs`. `GET /me` returns `user.is_platform_admin`.

**System**
`GET /healthz` · `GET /readyz` · `GET /api/v1/openapi.yaml`

## Notable error codes
`VALIDATION_FAILED` · `UNAUTHENTICATED` · `TOKEN_EXPIRED` · `SESSION_REVOKED` · `FORBIDDEN` · `TENANT_SUSPENDED` · `BRANCH_ACCESS_DENIED` · `RESOURCE_NOT_FOUND` · `CONFLICT` · `VERSION_CONFLICT` · `INVALID_TRANSITION` · `IDEMPOTENCY_KEY_REUSED` · `ONBOARDING_INCOMPLETE` · `INSUFFICIENT_STOCK` · `CREDIT_LIMIT_EXCEEDED` · `PERIOD_LOCKED` · `PRICE_CHANGED` · `TAX_RULE_UNRESOLVED` · `TAX_STATUTORY_BLOCK` · `USE_CREDIT_NOTE` · `OVER_DISPATCH` · `ALREADY_INVOICED` · `OTP_INVALID` · `OTP_EXPIRED` · `RATE_LIMITED` · `INTERNAL_ERROR`
