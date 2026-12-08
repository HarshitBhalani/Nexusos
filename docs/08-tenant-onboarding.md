# 08 — Tenant Self-Onboarding Flow

## Registration & verification

```mermaid
sequenceDiagram
  participant U as Owner (browser)
  participant API
  participant DB as Postgres
  participant Q as Worker/Email
  U->>API: POST /auth/register {owner, business, password, terms} + Idempotency-Key
  API->>DB: upsert pending_registrations (by email, idempotency key)
  API->>Q: enqueue email OTP (critical queue)
  API-->>U: 202 {registration_id, resend_after}
  U->>API: POST /auth/register/verify {registration_id, otp}
  API->>DB: BEGIN tx
  Note over API,DB: lock pending row FOR UPDATE<br/>check not consumed, not expired, attempts<5<br/>create user (or link existing verified user)<br/>create tenant(status=onboarding) + settings<br/>clone system roles; create owner membership<br/>create onboarding_progress + 10 steps<br/>mark pending consumed; audit; outbox
  API->>DB: COMMIT
  API-->>U: 201 {access_token} + refresh cookie
  U->>U: redirect /t/{slug}/onboarding
```

Idempotency rules
- Same email re-registering while pending → same pending row updated, new OTP, cooldown respected.
- Verify called twice (double-click, retry) → second call sees `consumed_at` and returns the **same** tenant/session result for the same registration (stored `tenant_id`), never a second tenant.
- Email already belongs to a verified user → registration says "check your email"; the email tells them to sign in and use "Create another business" (an existing user can create additional tenants from the tenant switcher, which runs the same wizard).

## Wizard

| # | Step key | Required | Writes to |
|---|---|---|---|
| 1 | `business_profile` | ✅ | tenants, tenant_settings, files (logo) |
| 2 | `entities_tax` | ✅ | business_entities, tax settings, number_series defaults |
| 3 | `branches` | ✅ | branches, business hours, default branch |
| 4 | `modules` | ✅ | tenant_settings.enabled_modules, order_types defaults |
| 5 | `products` | optional | categories, brands, units, products, opening stock (via import job or manual) |
| 6 | `customers` | optional | customer_groups, customers, opening balances (ledger entries) |
| 7 | `team` | optional | invitations |
| 8 | `printing` | optional | print_templates (cloned defaults + header/footer/logo) |
| 9 | `notifications` | optional | notification preferences, theme |
| 10 | `review` | ✅ | onboarding_progress.completed, tenant.status → active |

### Persistence model
- **Draft save:** `PUT /onboarding/steps/{key}/draft` stores partial form data in `onboarding_steps.data` (debounced autosave every 2s + on blur). Refresh never loses input.
- **Complete step:** `POST /onboarding/steps/{key}/complete` validates fully and writes real records in one tx, then marks the step `completed`. Steps are **upserts**: re-completing step 3 updates existing branches (matched by id), never duplicates them.
- **Skip:** optional steps only → `skipped`; shown later in the setup checklist.
- **Resume:** `GET /onboarding` returns all step statuses + `current_step` (first required step not completed, else first pending). The frontend routes there. Backend is the source of truth.
- **Status:** `not_started` → `in_progress` (first draft/complete) → `completed` (review done). `action_required` when a completed step becomes invalid (e.g. default branch archived, entity missing GSTIN while regime=gst).
- Steps 5–9 can run after launch; tenant becomes `active` once required steps 1–4 + review are done.

### Gating
`RequireOnboarded` guard: while tenant status is `onboarding`, all workspace routes redirect to the wizard. API side: business endpoints return `409 ONBOARDING_INCOMPLETE` for an onboarding tenant except onboarding, master-data (used by steps 5–6), team and settings endpoints.

**As built (Phase 4C):** gating is in the web app only. While the tenant is `onboarding`, people with `tenant.settings.manage` are sent from the dashboard to `/t/:slug/onboarding`; other workspace pages stay reachable (the wizard links to them for products and customers) under a "Continue setup" banner. Everyone else sees a "setup in progress" page. The server-side `ONBOARDING_INCOMPLETE` gate is not built yet. The wizard has 8 steps: `business_profile`, `entities_tax`, `branches`, `modules`, `products`, `customers`, `team`, `preferences`, then review and launch; printing and notification steps arrive with those modules.

### Imports (steps 5–6)
`GET /imports/templates/{kind}` (xlsx) → upload file → `POST /imports {kind, file_id}` → worker parses and validates rows into `import_rows` → `GET /imports/{id}` shows preview + row errors → `POST /imports/{id}/commit {mode: skip_duplicates | update_existing}` → worker inserts in batches of 500 inside tx; job is resumable and re-commit is a no-op. Max 10,000 rows per file in V1.

## Post-launch: setup checklist & tours
- `GET /onboarding/checklist` lists skipped/optional tasks, pending invitations, and missing configuration (no products, no payment modes, printers not configured). Visible to Owner/Admin on the dashboard until dismissed.
- **Welcome screen** on first login per user per tenant.
- **Tours** are config-driven (`modules/onboarding/tours/*.ts`): each tour has `key`, `roles`/`permissions` required, `workspace`, ordered steps targeting `data-tour="..."` anchors. The tour runner picks tours the user is eligible for (role + enabled modules + branch type). Progress stored in `user_tours`; restart from Help menu.
  - Owner/Admin: dashboard, navigation, settings, team, reports.
  - Cashier: POS counter, barcode, payment, receipt, counter board.
  - Salesperson: customers, quotation, new order.
  - Accountant: invoices, receive payment, outstanding, reports.
  - Delivery: My Deliveries, proof, COD.
  - Inventory Manager: stock, adjustments, transfers, low stock.

**As built (Phase 4E):**
- **Checklist:** items come from real records: products, customers, a second active member, price lists, plus a "fix" item for each `action_required` step. Payment modes and printers join when those modules exist. Shown on the management dashboard to holders of `tenant.settings.manage` once the business is active, until everything is done or it is hidden (`POST /onboarding/checklist/dismiss`).
- **Welcome:** a card on the first visit to each workspace (per user and tenant) offering the tour; "Not now" counts as dismissed.
- **Tours:** `web/src/modules/tours`. Two tours so far: `management_basics` and `workspace_basics` (Retail/Bulk). Steps are dropped when the user lacks the step's permission or the anchor isn't on screen (e.g. no business switcher for someone in one business). Outcomes are stored in `user_tours` as `completed` (reached the last step) or `dismissed` through `GET /me/tours` and `PUT /me/tours/{tour_key}`; "Take a tour" in the account menu replays it. Role tours for POS, orders, deliveries and stock come with those modules.

## Platform monitoring
Platform admin tenant directory shows onboarding status, current step, last activity. "Stuck" = `in_progress` and no step update for 72h; "inactive" = active tenant with no login for 14 days. Filterable lists only — no access to tenant business data.
