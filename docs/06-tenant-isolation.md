# 06 — Tenant Isolation Strategy

Isolation uses five independent layers. Any single layer failing must not leak data.

## Layer 1 — Tenant resolution (never trust the client)
1. Access token (JWT) carries `sub` (user), `sid` (session), and **`tid`** (active tenant) + `mid` (membership).
2. `Tenant` middleware loads the membership `(tid, sub)` from cache (Redis, 60s TTL, invalidated on membership change) and verifies: membership `active`, tenant `active` (or `onboarding` for onboarding routes), user not locked.
3. Switching tenant = `POST /auth/switch-tenant {tenant_id}` → server checks membership → issues a new access token. A tenant ID in a URL, body or header is never used to pick the tenant; the URL slug is cosmetic and validated to match `tid`.
4. Suspended tenant → `403 TENANT_SUSPENDED` on every tenant route.

## Layer 2 — Branch access
- `X-Branch-ID` header / `branch_id` params are **requests**, validated against `membership_branches` (or `all_branches`).
- Services re-check branch access for any entity loaded by ID (e.g. an order belongs to branch B → user must have B).
- List endpoints add `branch_id = ANY($allowed)` automatically via the query builder.

## Layer 3 — Explicit query filters
Every repo query on a tenant-owned table includes `tenant_id = $1`. sqlc queries are reviewed by a CI lint (`scripts/check-tenant-filter`) that fails if a query touching a tenant table lacks `tenant_id`. Lookups by ID are always `WHERE tenant_id = $1 AND id = $2` → wrong tenant gives **404**, never 403 (don't confirm existence).

## Layer 4 — PostgreSQL Row-Level Security
```sql
ALTER TABLE orders ENABLE ROW LEVEL SECURITY;
ALTER TABLE orders FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON orders
  USING (tenant_id = current_setting('app.tenant_id', true)::uuid)
  WITH CHECK (tenant_id = current_setting('app.tenant_id', true)::uuid);
```
- App connects as role `nexus_app` (not owner, no `BYPASSRLS`).
- `app.tenant_id` set with `SET LOCAL` inside every transaction (safe with pgxpool — resets at tx end). Unset → `NULL` → zero rows.
- Sign-in flows also run as `nexus_app`, with an explicit RLS scope (`WithScopeTx`):
  - login and `/me`: `app.user_id` only. The `memberships` policy lets a user read their own memberships in any tenant, and `tenants` shows the user's tenants. Roles are read by switching `app.tenant_id` per tenant inside the transaction.
  - registration: `app.tenant_id` = the tenant being created, so every insert still passes `WITH CHECK`.
  - users, sessions, refresh tokens and pending registrations are global tables without tenant data.
- Background maintenance (purging expired auth rows, audit partitions) runs as `nexus_worker`, a member of `nexus_platform`. It has no access to tenant tables. Platform admin flows arrive later.
- Migrations run as `nexus_owner`. `FORCE ROW LEVEL SECURITY` applies to the table owner too, so a future *data* migration on tenant tables must run as a role with `BYPASSRLS` (locally the owner is a superuser). Schema-only migrations are unaffected.

## Layer 5 — Referential integrity
Composite FKs `(tenant_id, x_id) → x(tenant_id, id)` make it impossible to attach a tenant-A customer to a tenant-B order even if app code is wrong.

## Non-HTTP paths
| Path | Rule |
|---|---|
| Background jobs | Payload has `tenant_id`; worker opens `WithTenantTx`; job enqueue only from tenant context. |
| Outbox relay | Runs as platform role; publishes to channel `t:{tenant_id}`; never reads business tables. |
| SSE | Connection bound to (user, tenant, session); server filters events by tenant + user + branch before sending. |
| Files | Key prefix `tenants/{tid}/`; presigned URL issued only after permission check; TTL 5 min. |
| Exports/reports | Generated in worker with tenant tx; file stored under tenant prefix; downloadable only by requester or roles with export permission. |
| Search | Same query builder → tenant + branch + permission filters. |
| Cache keys | Always prefixed `t:{tid}:`. |
| Logs | Include `tenant_id`; never include another tenant's data in error messages. |

## Platform admin
Platform admin routes (`/api/v1/platform/*`) use `nexus_platform` role and see tenant **metadata only** (name, status, owner, branch count, onboarding status, created/last active). Business data requires an approved `support_access_grants` row; then a support session token with `tid` + `actor_type=platform_support` is issued and every request audited.

## Tests (mandatory, CI-blocking)
- For every tenant-owned resource endpoint: create in tenant A, call with tenant B token → 404 (GET/PUT/DELETE) and not present in B's list/search/export.
- Attempt to reference A's IDs inside B's create payloads (customer_id, variant_id, branch_id) → 422/404.
- RLS test: run raw query in a tx without `app.tenant_id` → 0 rows; with B's ID → no A rows.
- Job test: job with tenant B context cannot read tenant A rows.
- An auto-generated test matrix iterates the route table so new endpoints can't skip coverage.
