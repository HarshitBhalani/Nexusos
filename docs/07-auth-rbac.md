# 07 — Authentication & RBAC

## Credentials
- Passwords: argon2id (m=64MB, t=3, p=2), min 10 chars, checked against a breached-password list (k-anonymity or bundled top-100k).
- OTP: 6 digits, stored as HMAC-SHA256 hash, TTL 10 min, max 5 attempts, resend cooldown 60s, max 5 sends/hour per email. Single use.

## Tokens
| Token | Form | Lifetime | Storage |
|---|---|---|---|
| Access | JWT (EdDSA), claims `sub, sid, tid, mid, perms_v, exp` | 15 min | JS memory only |
| Refresh | Opaque 256-bit random, hashed in DB | 30 days sliding, 90 days absolute | httpOnly, Secure, SameSite=Strict cookie, path `/api/v1/auth` |

**Rotation with reuse detection:** each refresh issues a new token for the same session (the session is the token family) and marks the old one `used_at`. Presenting a used token revokes the session and all its tokens (theft signal) and emails the user. Exception: within 10 s of a rotation the old token gets `409 REFRESH_RACE` (another tab refreshed at the same moment; the browser already holds the new cookie) and the client retries once. The web client also serialises refreshes across tabs with Web Locks. Revoked sessions are also marked in Redis (`rs:{session_id}`, TTL = access-token lifetime), so their access tokens stop working immediately.

CSRF: refresh endpoint only accepts the cookie when the request also has `X-Requested-With` and a matching `Origin`; other endpoints use bearer tokens (not cookies), so they are CSRF-immune.

## Sessions
- One `sessions` row per device login; user can list and revoke sessions (`/me/sessions`).
- Logout revokes session + refresh family, deletes FCM device token for that session.
- Password change/reset revokes all other sessions.
- Access tokens can't be revoked early, so short TTL + `perms_v` (permission version) check: membership/role changes bump `perms_v`; middleware compares to cached value and forces refresh on mismatch.

## Abuse protection
Redis sliding-window limits: login 5/min per email + 20/min per IP; OTP verify 5 per code; register 3/hour per IP; forgot-password 3/hour per email. Account lock (Redis, keyed by the hashed, lower-cased email, so unknown emails lock the same way): 10 failed logins within 15 min → locked 15 min, doubling for each repeat lock within 24 h (max 24 h); `429 ACCOUNT_LOCKED` with `Retry-After`. Client IPs come from `X-Forwarded-For` only when the peer is in `TRUSTED_PROXIES`. Responses don't reveal whether an email exists (register/forgot return the same message).

## RBAC model

```
Permission key = <module>.<resource>.<action>   e.g. orders.order.transfer, reports.sales.export
Role          = set of permission keys (tenant-defined or cloned from system templates)
Membership    = user in tenant → roles[] + branch scope (all | list)
Effective     = union of role permissions, applied only within allowed branches
```

- Permissions catalogue is defined in code (`internal/permissions/catalogue.go`) and synced to the `permissions` table on migrate. Each entry has module, page, action, description, and whether it is branch-scoped.
- **Module level**: permission keys are grouped by module; disabled modules (tenant_settings.enabled_modules) remove all their permissions at evaluation time.
- **Page level**: `<module>.<page>.view`.
- **Action level**: view/create/edit/delete/approve/cancel/export/print/transfer/finalise.
- **Branch level**: branch-scoped permissions apply only for branches in the membership scope.

### System role templates (cloned into each tenant at creation, editable except Owner)
| Role | Summary |
|---|---|
| Owner | Everything, incl. billing-ready settings, ownership transfer. Cannot be edited or removed; ≥1 owner always. |
| Admin | Everything except ownership transfer and deleting the tenant |
| Manager | Operations across assigned branches, approvals, reports |
| Accountant | Invoices, payments, credit notes, customer balances, reports, FY closing |
| Cashier | POS, counter board, own sales history, receipt reprint |
| Salesperson | Customers (create pending approval), quotations, orders |
| Delivery Staff | My deliveries, status updates, proof, COD |
| Inventory Manager | Products (no cost unless granted), stock docs, production, stock reports |

Sensitive permissions flagged in catalogue: `products.cost.view`, `pricing.override`, `invoices.invoice.create_early`, `tax.supply_facts.correct` (corrects factual tax inputs only; can never bypass a statutory block, R6), `invoices.invoice.discard`, `invoices.invoice.cancel_review`, `orders.supply_status.set_uncertain`, `inventory.settings.manage` (negative stock / reservation enforcement), `orders.order.cancel`, `retail.sale.void`, `invoices.invoice.cancel`, `payments.payment.refund`, `finance.period.reopen`, `team.role.manage`. Granting them is audited.

### Enforcement
1. Route-level: `r.With(perm.Require("orders.order.transfer")).Post(...)`.
2. Service-level: resource checks (branch ownership, "own records only" for cashier history and delivery staff).
3. Frontend: `/me/permissions` → `usePermission(key)` hides UI only. Never relied on.

## Platform admins
`users.is_platform_admin` — separate from tenant roles, uses `/platform` routes, mandatory TOTP once 2FA ships (post-V1: until then, restrict platform admin login by IP allowlist config).
