# 11 — Module Dependency Map

Arrows mean "may call the service interface of". No cycles allowed; enforced by a Go architecture test (`tests/arch_test.go` using `go list -deps`).

```mermaid
flowchart TD
  subgraph Kernel["Kernel (everyone may use)"]
    shared[shared: money, errors, ids, pagination]
    db[database: tx manager]
    tenancy
    permissions
    audit
    events[events: outbox]
    files
    numseries[numberseries]
  end

  auth --> users
  users
  tenants --> branches
  onboarding --> tenants & branches & taxes & products & customers & team & printing & settings
  team --> users & roles
  roles
  settings
  taxes
  products --> taxes
  pricing --> products & customers
  customers
  inventory --> products & branches
  orders --> customers & products & pricing & taxes & inventory
  retail --> orders & payments & inventory
  quotations --> orders & pricing
  transfers --> orders & inventory & branches
  deliveries --> orders & inventory
  invoices --> orders & taxes & numseries & receivables
  payments --> receivables & invoices
  receivables[receivables: AR ledger] --> customers
  finance[finance: FY & closing] --> receivables & invoices
  reports -.reads.-> orders & invoices & payments & inventory & receivables & deliveries
  search -.reads.-> customers & products & orders & invoices & payments & team & branches
  notifications --> events
  printing --> files
  platform -.metadata.-> tenants & onboarding
```

## Rules
1. **Kernel** packages have no dependency on any business module.
2. **Upward events, downward calls:** lower modules never call higher ones. When `inventory` must tell `orders` something, it emits an outbox event; `orders` subscribes. Example: `payments` doesn't call `orders`.
3. `invoices` writes AR ledger entries by calling `receivables.Post`, so the ledger has a single writer interface.
4. `reports` and `search` are **read-only** and may use their own read-optimised SQL over other modules' tables (allowed exception, documented per query). They never write.
5. `notifications` depends only on events — modules emit events, they don't call notifications directly.
6. `onboarding` is an orchestrator: it calls other modules' services so business validation isn't duplicated.

## Build order derived from the graph
Kernel → auth/users/tenants/branches/roles/team → taxes/products/customers/pricing/settings → onboarding (needs all previous) → inventory → orders → retail/quotations/transfers/deliveries → receivables/invoices/payments → finance → notifications/search/printing (full) → reports → platform.
