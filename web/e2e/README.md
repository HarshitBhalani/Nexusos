# NexusOS browser smoke suite (Playwright): not yet runnable

**Status:** this is a route smoke check, not a workflow acceptance suite. Each test signs in and checks that the pages for a PRD workflow area render; it does not create orders, invoices or payments through the UI. Playwright is not a dependency of `web/` (so `npm run lint`/`vitest` skip `e2e/`), and the suite has not been run. The workflows themselves are verified by the Go integration suite (`server/tests/integration`, against a real database) and the Vitest page tests.

To make it real: add `@playwright/test` to `web/`, seed a tenant (owner, branch, product with stock, customer), and turn each block below into a flow that performs the workflow and checks its result.

## Areas visited

1. Registration, OTP email verification & sign-in (`/register`, `/register/verify`, `/login`)
2. Guided tenant onboarding wizard & launch (`/t/:slug/onboarding`)
3. Business entities (GSTIN/state) & multi-branch setup (`settings/business-entities`, `settings/branches`)
4. Team invitations, custom roles & member permissions (`settings/roles`, `settings/team`, `/invite/:token`)
5. Catalogue master data, products & variants (`catalog/*`)
6. Customers, credit limits/days, customer groups & approval (`customers`, `customer-groups`)
7. Price groups, price lists & rate checks (`pricing/*`)
8. Inventory balances, opening stock, stock documents & transfers (`inventory/*`)
9. Retail POS till session open, billing & session close (`retail/pos`)
10. Credit notes, sales returns & refund receipts (`billing/credit-notes`, `billing/refunds`)
11. Bulk quotations creation, approval & conversion (`bulk/quotations`)
12. Bulk orders reservation enforcement & confirmation (`bulk/orders`)
13. Inter-branch bulk order transfers (`bulk/transfers`)
14. Dispatches, invoice consolidation & partial invoicing (`bulk/dispatches`)
15. Drivers, delivery runs, proof capture & COD settlement (`bulk/delivery-runs`, `bulk/deliveries/mine`)
16. Customer payments, allocation, reconciliation & cancellation (`billing/payments`, `billing/ageing`)
17. Financial years, accounting period locks & FY close (`finance/financial-years`)
18. Operational/GST/Receivables/Inventory reports & CSV/XLSX export (`reports`)
19. In-app notifications SSE bell, Ctrl+K global search & print/PDF preview (`notifications`, `settings/print-templates`)
20. Tenant audit logs, menu customisation, platform admin suspend/resume & audited support-access grant (`/platform/*`)

## Running Locally

```bash
# Start backend + web stack first (from repo root):
docker compose up -d --build

# Run Playwright against the live app (requires Playwright installed in CI or external dev env):
cd web
E2E_BASE_URL=http://localhost:3000 npx playwright test e2e/workflows.spec.ts
```
