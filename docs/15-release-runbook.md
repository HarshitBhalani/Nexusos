# 15 — Production Release & Operations Runbook

## 1. Mandatory Release Gate (R8 GST Compliance)
Before enabling production billing (`APP_ENV=production`):
- Review `docs/compliance/gst-decision-table.md` and `docs/compliance/gst-scenarios.md` with a qualified GST practitioner.
- Obtain formal written sign-off on invoice, Bill of Supply, credit note, bill-to-ship-to, composition blocks, and SEZ rules.
- **No GST-compliance claim may be published before R8 sign-off is recorded.** Note that `APP_ENV=production` refuses unreleased tax rule sets (`TAX_RULES_NOT_RELEASED`).

## 2. Pre-Release Automated Verification
Run full CI checks (`.github/workflows/ci.yml`):
1. `cd server && gofmt -l . && go vet -tags integration ./... && go test -race -count=1 ./...`
2. `cd server && go test -race -count=1 -tags=integration ./tests/...` (includes `TestDatabaseRLSAndPrivilegeAudit` and `TestHTTPRouteAndSecurityHardening`)
3. `cd web && pnpm lint && pnpm typecheck && pnpm test && pnpm build`
4. Validate `server/api/openapi.yaml` via Redocly lint
5. Verify non-root Docker image builds (`api`, `migrate`, `worker`, `scheduler`, `web`)
6. Run `deploy/load/k6-nfr.js` against staging to verify NFR latency targets (`p95 < 300ms` reads, `< 600ms` writes, `< 1000ms` POS)
7. Run `web/e2e/workflows.spec.ts` against `docker compose` stack

## 3. Zero-Downtime Deployment Procedure
1. Capture pre-deploy Postgres snapshot / base backup.
2. Run migrations strictly forward (`docker compose run --rm migrate up`); verify `schema_migrations` dirty = `false`.
3. Rolling restart `api`, `worker`, and `scheduler` with `AUTH_JWT_SEED`, `AUTH_OTP_SECRET`, `STORAGE_SIGNING_KEY` injected from secret manager (never ephemeral in staging/production).
4. Verify `/healthz` (`200 ok`), `/readyz` (`200 ready`), and `/api/v1/platform/health` (`healthy`).
5. Reload `web` nginx container serving the built SPA with CSP + security headers (`web/nginx.conf`).

## 4. Rollback
1. Roll back application containers (`api`, `worker`, `scheduler`, `web`) to previous immutable image tag.
2. Only run downward migrations when backwards compatibility requires it; validate against staging first using `TestMigrationsRoundTrip`.

## 5. Backup & PITR Restore Drill
1. Enable continuous WAL archiving and encrypted daily base backups (`pg_basebackup` / managed Postgres PITR).
2. Scheduled quarterly restore drill:
   - Restore latest base backup + WAL to a clean restore host targeting a known timestamp `T`.
   - Start `nexus_api` in read-only test verification mode and run `TestAuditPartitionsExist` / balance reconciliation queries (`stock_balances.on_hand = Σ stock_movements.qty`, `customer_balances.balance = Σ debit - credit`).
   - Record recovery time objective (RTO) and recovery point objective (RPO) evidence.

## 6. Monitoring & Alerts
Load `deploy/monitoring/alerts.yml` into Prometheus / Alertmanager to monitor:
- API 5xx rate > 2%
- Read p95 > 300ms / Write p95 > 600ms
- Postgres pool saturation > 85%
- Asynq worker failure spikes
- Refresh-token reuse spikes (`nexusos_auth_refresh_reuse_total`)
