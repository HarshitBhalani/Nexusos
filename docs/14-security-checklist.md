# 14 — Security Checklist

Use at every phase exit (for features in that phase) and fully before release.

## Tenancy & authorization
- [ ] Tenant ID resolved only from the authenticated membership, never from request input
- [ ] Every tenant-owned table has `tenant_id`, composite FKs and RLS (`FORCE`) enabled
- [ ] Every repo query filters `tenant_id`; CI lint passes
- [ ] App DB role has no `BYPASSRLS`, no DDL, no UPDATE/DELETE on `audit_logs`
- [ ] Wrong-tenant lookups return 404
- [ ] Branch access re-checked for entities loaded by ID
- [ ] Every route has an explicit permission (route table test fails on missing)
- [ ] No privilege escalation via role edit or invitation
- [ ] Platform admin access to tenant data only via approved, expiring, audited grant
- [ ] Isolation suite covers all endpoints, jobs, exports, files, search, SSE

## Authentication & sessions
- [ ] argon2id hashing; breached-password check
- [ ] OTP hashed, single-use, attempt-limited, expiry enforced
- [ ] Access token in memory only; refresh in httpOnly/Secure/SameSite=Strict cookie
- [ ] Refresh rotation with reuse detection revokes the family
- [ ] Logout / password change revoke sessions and FCM tokens
- [ ] Rate limits on login, register, OTP, forgot, invitations
- [ ] No user enumeration in register/login/forgot responses
- [ ] JWT signing key rotation supported (`kid`)

## Input & output
- [ ] All input validated server-side (types, lengths, ranges, enums)
- [ ] Sorting/filtering only via allowlists; no string-built SQL
- [ ] Request body size limits (1 MB JSON default; uploads via presigned URLs with size/MIME limits)
- [ ] File uploads: MIME sniffed server-side, images re-encoded, CSV/XLSX parsed with limits (rows, cells, zip-bomb guard), formula injection escaped in exports (`=`,`+`,`-`,`@` prefixes)
- [ ] HTML print templates: user-provided text escaped; no raw HTML from users
- [ ] Errors never expose SQL, stack traces or internal hosts

## Data protection
- [ ] TLS everywhere; HSTS
- [ ] Security headers: CSP (no inline scripts except theme bootstrap hash), X-Content-Type-Options, Referrer-Policy, frame-ancestors none
- [ ] CORS restricted to known web origins
- [ ] Secrets from env/secret manager; none in repo, images, logs or frontend bundle (CI secret scan)
- [ ] PII (email, phone, GSTIN) redacted in logs
- [ ] Buckets private; presigned URLs short-lived; keys tenant-prefixed
- [ ] Backups encrypted; restore tested

## Financial & business integrity
- [ ] Money as NUMERIC/decimal end to end; no floats
- [ ] Server recomputes all totals/taxes; client totals not trusted
- [ ] Posting operations transactional; idempotency keys on checkout, payments, transfers, registration, imports
- [ ] Row locks with documented lock order; serialization failures retried
- [ ] Finalised documents immutable; corrections via credit note/reversal
- [ ] Locked periods reject postings
- [ ] Sensitive actions audited with actor, reason, before/after (incl. early invoicing, price override, tax fact correction, draft discard, invoice cancellation)
- [ ] App role has no DELETE on invoice tables; invoice numbers never reused; status changes only through invoice service functions
- [ ] No override path for statutory GST blocks (code review + test)
- [ ] GST practitioner sign-off received (R8). No GST-compliance claim before it

## Infrastructure
- [ ] Containers run as non-root, minimal base images, pinned versions
- [ ] Dependency scanning (govulncheck, npm audit / osv-scanner) in CI
- [ ] Health endpoints expose no sensitive info
- [ ] Monitoring alerts: error rate, latency, job failures, DB pool saturation, auth anomaly (refresh reuse spikes)
