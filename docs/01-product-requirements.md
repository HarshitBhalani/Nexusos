# 01 — Product Requirement Breakdown

## Personas

| Persona | Primary workspace | Core jobs |
|---|---|---|
| Tenant Owner | Management | Set up business, see numbers, manage staff |
| Tenant Admin / Manager | Management, Bulk | Run branches, approve, oversee orders |
| Accountant | Management | Invoices, payments, outstanding, closing |
| Cashier | Retail | Fast checkout, receipts, counter board |
| Salesperson | Bulk | Quotations, orders, customer follow-up |
| Delivery Staff | Bulk (mobile) | My deliveries, proof, COD collection |
| Inventory Manager | Management | Stock, transfers, production, adjustments |
| Platform Super Admin | Platform (separate app area) | Tenants, status, onboarding health |

## Workspaces

Workspaces are navigation lenses over the same modules, not separate apps.

- **Retail** — POS counter, counter board, sales history, day close.
- **Bulk** — Orders board/list, quotations, transfers, deliveries.
- **Management** — Dashboard, customers, products, pricing, inventory, invoices, payments, reports, settings, team.

A workspace is shown only if the tenant enabled its modules (onboarding step 4) and the user has permission.

## Module breakdown and V1 scope

| Module | V1 must-have | Later |
|---|---|---|
| Auth & Sessions | Register, email OTP verify, login, refresh rotation, logout, forgot/reset, device sessions, lockout, rate limits | TOTP 2FA, SSO |
| Tenancy | Tenants, branches, business entities, memberships, tenant switching | Plans & billing |
| RBAC | System roles, custom roles, module/page/action/branch permissions | Field-level permissions |
| Onboarding | Registration, 10-step wizard, persistence/resume, checklist, invitations, role tours | Industry templates with sample data |
| Customers | Directory, groups/outlets, credit limit/days, opening balance, price group, approval workflow, history tabs | Loyalty |
| Products | Products, variants, SKU/barcode, category/brand/unit, HSN, images, active state | Bundles/combos |
| Pricing | Standard, price lists, price groups, customer-specific, effective dates, bulk edit, import/export, price source | Promotions engine |
| Tax | Pluggable engine, GST plugin (CGST/SGST/IGST, composition), inclusive/exclusive | Other countries, e-invoicing |
| Inventory | Balances, movements ledger, opening, adjustments, transfers, requests, damage, production, low-stock alerts, negative-stock policy | BOM, batches/expiry, FIFO costing |
| Retail POS | Grid, search, barcode, shortcuts, cart, discounts, split payments, on-account, receipt, history, reprint, void/refund, counter board | Offline selling, customer display |
| Bulk Orders | Order create, configurable types, state machine, board/list, filters, late flags, bulk actions, export | Recurring orders |
| Quotations | Create, expiry, approve/reject, convert, history | E-sign |
| Order Transfers | Request/accept/reject, history, notifications, concurrency safety | Partial transfers |
| Delivery | Drivers, assignment, schedule, daily sheet, My Deliveries, proof (photo/signature), COD, returns/damage | Route optimisation, live GPS |
| Invoicing | Number series, draft→finalise, tax, discounts, round-off, due dates, PDF, credit notes, cancellation, consolidated invoicing | E-invoicing |
| Payments | Modes, receive, allocate, partial, unallocated credit, adjustments, refunds, receipts, reconciliation | Gateway capture |
| Reports | ~17 listed reports, filters, totals, Excel/PDF export via jobs | Custom report builder |
| Financial Year | FY config, period locks, month/quarter/year close, carry-forward, reopen | — |
| Notifications | Durable records, SSE, FCM, centre, preferences | Email digests per role |
| Search | Ctrl/Cmd+K, grouped, permission-aware, recent searches | Full-text ranking via OpenSearch |
| Printing | Templates (receipt/invoice/slips/statement), 58/80mm/A4, preview, versions, server PDF | Local print agent for silent printing |
| Settings | Business, branch, user, menu, app preferences | — |
| Platform Admin | Tenant directory, suspend/resume, onboarding monitoring, audited support access | Usage analytics |
| Audit | Append-only log of important actions, viewer with filters | Export to SIEM |

## Non-functional requirements

- **Performance:** p95 API < 300 ms for reads, < 600 ms for posting operations at 50 concurrent users per tenant. POS add-to-cart is client-side; checkout < 1 s.
- **Scale target (V1):** 1,000 tenants, 10 branches each, 1M orders/year platform-wide on a single Postgres instance.
- **Availability:** 99.5% monthly in V1.
- **Accessibility:** WCAG 2.1 AA for core flows, full keyboard operation of POS and search.
- **Browsers:** last two versions of Chrome, Edge, Firefox, Safari. Tablet (≥768px) for POS; mobile (≥360px) for delivery and approvals.
- **Data retention:** financial records kept ≥ 8 years (Indian GST requirement). Audit logs ≥ 2 years online.
