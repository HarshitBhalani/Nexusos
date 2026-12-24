# 14 — Security Checklist

Use at every phase exit (for features in that phase) and fully before release.
_Status updated in Phase 11A/11B: engineering controls verified via code and `hardening_test.go`; runtime/practitioner production sign-off items remain release-gated._

## Tenancy & authorization
- [x] Tenant ID resolved only from the authenticated membership, never from request input (`middleware.RequireTenant`)
- [x] Every tenant-owned table has `tenant_id`, composite FKs and RLS (`FORCE`) enabled (verified by `TestDatabaseRLSAndPrivilegeAudit`)
- [x] Every repo query filters `tenant_id`. Enforced by RLS in the database, not by a lint: there is no static check that every query carries the filter
- [x] App DB role (`nexus_app`) has no `BYPASSRLS`, no DDL, no UPDATE/DELETE on `audit_logs` (`TestAppRolePrivileges`, `TestDatabaseRLSAndPrivilegeAudit`)
- [x] Wrong-tenant lookups return 404 (`TestHTTPRouteAndSecurityHardening`)
- [x] Branch access re-checked for entities loaded by ID
- [x] Every route has an explicit permission or explicit self-service guard (`chi.Walk` unauthenticated 401 gate verified by `TestHTTPRouteAndSecurityHardening`)
- [x] No privilege escalation via role edit or invitation (`team_test.go`)
- [x] Platform admin access to tenant data only via approved, expiring, audited grant (`TestPlatformSupportAccessGrantsAndEnforcement`)
- [ ] Isolation suite covers all endpoints, jobs, exports, files, search, SSE. Partial: `TestTenantIsolation`, `TestInventoryBranchScopeAndIsolation`, `TestAuditLogsViewerAndIsolation`, the RLS audit and per-module wrong-tenant 404 checks; there is no generated test that walks every route as a second tenant

## Authentication & sessions
- [x] argon2id hashing; common-password check against a bundled list (`auth/common_passwords.txt`). No online breached-password (HIBP) lookup
- [x] OTP hashed, single-use, attempt-limited, expiry enforced
- [x] Access token in memory only; refresh in httpOnly/Secure/SameSite=Strict cookie
- [x] Refresh rotation with reuse detection revokes the family
- [x] Logout / password change / reset revoke sessions and FCM tokens (devices are tied to the registering session; `TestPushDevicesFollowSessions`)
- [x] Rate limits on login, register, OTP, forgot, invitations
- [x] No user enumeration in register/login/forgot responses
- [x] JWT signing key rotation supported (`kid`; the previous key stays valid for verification via `AUTH_JWT_PREVIOUS_SEED`/`AUTH_JWT_PREVIOUS_KEY_ID`, `TestTokenKeyRotation`)

## Input & output
- [x] All input validated server-side (types, lengths, ranges, enums)
- [x] Sorting/filtering only via allowlists; no string-built SQL (`listq`, verified by `TestHTTPRouteAndSecurityHardening`)
- [x] Request body size limits (1 MB JSON default; uploads via presigned URLs with size/MIME limits)
- [x] File uploads: MIME sniffed server-side, images re-encoded, CSV/XLSX parsed with limits (rows, cells, zip-bomb guard), formula injection escaped in exports (`=`,`+`,`-`,`@` prefixes)
- [x] HTML print templates: user-provided text escaped (`html/template`); no raw HTML from users
- [x] Errors never expose SQL, stack traces or internal hosts (`apperr`, `Recoverer`)

## Data protection
- [ ] TLS everywhere (reverse proxy / edge termination in production); [x] HSTS emitted on TLS / `X-Forwarded-Proto: https` (`security.go`)
- [x] Security headers: CSP (inline theme bootstrap moved to `/theme-init.js` under `script-src 'self'`), `X-Content-Type-Options`, `Referrer-Policy`, `frame-ancestors 'none'` (`nginx.conf`, `security.go`)
- [x] CORS restricted to known web origins
- [x] Secrets from env/secret manager; none in repo, images, logs or frontend bundle
- [x] PII/sensitive attributes (`password`, `token`, `secret`, `authorization`, `cookie`, `otp`, `api_key`, `phone`, `gstin`, `tax_id`, `pan`, `fcm_token`) redacted in logs (`logger.go`)
- [x] Buckets/files private; presigned URLs short-lived; keys tenant-prefixed
- [ ] Backups encrypted; live PITR restore drill executed on target staging infrastructure (`docs/15-release-runbook.md`)

## Financial & business integrity
- [x] Money as NUMERIC/decimal end to end (`shopspring/decimal`); no floats
- [x] Server recomputes all totals/taxes; client totals not trusted
- [x] Posting operations transactional; idempotency keys on checkout, payments, transfers, registration, imports
- [x] Row locks with documented lock order; serialization failures retried
- [x] Finalised documents immutable; corrections via credit note/reversal
- [x] Locked periods reject postings (`accounting_periods`, `CheckOpenPeriod`)
- [x] Sensitive actions audited with actor, reason, before/after (incl. early invoicing, price override, tax fact correction, draft discard, invoice cancellation, support access)
- [x] App role has no DELETE on invoice tables; invoice numbers never reused; status changes only through invoice service functions (`TestDatabaseRLSAndPrivilegeAudit`)
- [x] No override path for statutory GST blocks (`gst` engine + integration tests)
- [ ] GST practitioner sign-off received (R8). No GST-compliance claim before it (mandatory release gate)

## Infrastructure
- [x] Containers run as non-root, minimal base images, pinned versions (`server/Dockerfile`, `web/Dockerfile`)
- [x] Dependency scanning (`govulncheck`) configured in `.github/workflows/ci.yml`
- [x] Health endpoints expose no sensitive info (`/healthz`, `/readyz`, admin-only `/platform/health`)
- [x] Monitoring alerts defined (`deploy/monitoring/alerts.yml`): error rate, latency, job failures, DB pool saturation, auth anomaly (refresh reuse spikes). The series are served at `/metrics` on `METRICS_ADDR` by the API and worker (`internal/platform/metrics`, `TestRequestMetricsRecorded`); a Prometheus server and Alertmanager routing are deployment work, not in this repo
