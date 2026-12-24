# NexusOS

Multi-tenant business management, retail POS, billing and operations SaaS.
Go modular monolith + React/TypeScript SPA on PostgreSQL and Redis.

- **Design documents:** [docs/](docs/README.md). Start with [00-decisions.md](docs/00-decisions.md).
- **Roadmap and release runbook:** [docs/12-roadmap.md](docs/12-roadmap.md) (Phases 1–11 complete; production GST billing gated on **R8** practitioner sign-off per [docs/15-release-runbook.md](docs/15-release-runbook.md)).

## Repository layout

| Path | Contents |
|---|---|
| `server/` | Go API (`cmd/api`), worker (`cmd/worker`), scheduler (`cmd/scheduler`), migration runner (`cmd/migrate`), SQL migrations (`000001`–`000028`), OpenAPI contract (`api/openapi.yaml`) |
| `web/` | React + Vite frontend (`src/`) and Playwright 20-workflow E2E suite (`e2e/`) |
| `deploy/` | Postgres init scripts (`postgres/init/`), k6 NFR load suite (`load/`), Prometheus SLO alerts (`monitoring/`) |
| `compose.yaml` | Local stack: postgres, redis, migrate, api, worker, scheduler, web |
| `.github/workflows/` | CI |

## Prerequisites

Go 1.27+, Node 22 with pnpm 9, Docker Desktop.

## Run locally (recommended: API and web on the host)

```sh
# 1. Dependencies (Postgres 17 + Redis 7)
docker compose up -d postgres redis

# 2. Database schema (connects as the schema owner)
cd server
MIGRATE_DATABASE_URL="postgres://nexus_owner:nexus_owner_local@localhost:5432/nexusos?sslmode=disable" go run ./cmd/migrate up

# 3. API on http://localhost:8080 (connects as the restricted nexus_api role)
APP_ENV=local LOG_FORMAT=text \
DATABASE_URL="postgres://nexus_api:nexus_api_local@localhost:5432/nexusos?sslmode=disable" \
REDIS_URL="redis://localhost:6379/0" \
CORS_ALLOWED_ORIGINS="http://localhost:5173" \
STORAGE_SIGNING_KEY="bmV4dXNvcy1sb2NhbC1kZXYtb25seS1zaWduaW5nLWtleSE=" \
go run ./cmd/api

# 4. Worker (second terminal, in server/): sends email and runs imports/exports.
#    With MAIL_DRIVER=log the emails, including verification codes and
#    invitation links, are printed here instead of being sent.
#    TENANT_DATABASE_URL is the tenant (nexus_app) login used for import and
#    export jobs; locally that is nexus_api.
APP_ENV=local LOG_FORMAT=text MAIL_DRIVER=log \
DATABASE_URL="postgres://nexus_worker:nexus_worker_local@localhost:5432/nexusos?sslmode=disable" \
TENANT_DATABASE_URL="postgres://nexus_api:nexus_api_local@localhost:5432/nexusos?sslmode=disable" \
REDIS_URL="redis://localhost:6379/0" \
STORAGE_SIGNING_KEY="bmV4dXNvcy1sb2NhbC1kZXYtb25seS1zaWduaW5nLWtleSE=" \
go run ./cmd/worker
#    Optional: the scheduler (hourly auth cleanup, daily audit partitions) runs
#    with the same variables: go run ./cmd/scheduler

# 5. Web on http://localhost:5173 (proxies /api, /healthz, /readyz to :8080)
cd ../web && pnpm install && pnpm dev
```

On Windows PowerShell, set variables with `$env:NAME = "value"` before `go run`.

**Auth secrets.** In `local`/`test`, if `AUTH_JWT_SEED` and `AUTH_OTP_SECRET` are not set the API generates them at startup. Sessions and pending codes then don't survive a restart, which is fine for development. Staging and production require both.

**Upgrading a local database created before Phase 2.** The Postgres init script runs only on a fresh volume, so create the worker role once by hand:

```sh
docker compose exec postgres psql -U nexus_owner -d nexusos -c \
  "CREATE ROLE nexus_worker LOGIN PASSWORD 'nexus_worker_local' IN ROLE nexus_platform"
```

Alternatively, `docker compose down -v` deletes all local data and starts clean.

Full stack in containers (builds images; needs more disk space): `docker compose up --build`, then open http://localhost:3000.

## Checks

```sh
# Server
cd server
go vet ./... && go test ./...                         # unit tests
go test -tags=integration ./tests/...                 # integration: needs step 1 above;
                                                      # creates and drops its own database

# Web
cd web
pnpm lint && pnpm typecheck && pnpm test && pnpm build
```

## Endpoints

The full contract is in [server/api/openapi.yaml](server/api/openapi.yaml) (also served at `GET /api/v1/openapi.yaml`) and summarised in [docs/10-api-plan.md](docs/10-api-plan.md).

| Group | Key Endpoints |
|---|---|
| System | `GET /healthz`, `GET /readyz`, `GET /api/v1/system/info` |
| Auth & Me | `/api/v1/auth/*` (register, verify, login, refresh, logout, switch-tenant, password forgot/reset), `/api/v1/me*` (`preferences`, `tables/{key}`, `tours/{key}`, `sessions`, `password`) |
| Tenant, Access & Onboarding | `/api/v1/tenant`, `/business-entities`, `/branches`, `/roles`, `/permissions/catalogue`, `/onboarding/*`, `/team/*`, `/invitations/*` |
| Master Data & Stock | `/categories`, `/brands`, `/units`, `/tax-classes`, `/products`, `/customers`, `/customer-groups`, `/price-groups`, `/price-lists`, `/inventory/*`, `/stock-documents`, `/files/*`, `/imports/*`, `/exports/*` |
| Sales, Billing & Delivery | `/pos/*`, `/quotations/*`, `/orders/*`, `/order-types`, `/transfers/*`, `/dispatches/*`, `/drivers`, `/delivery-runs/*`, `/deliveries/mine`, `/invoices/*`, `/payments/*`, `/refunds/*`, `/credit-notes/*` |
| Finance, Printing & Realtime | `/financial-years/*`, `/periods/*`, `/reports/*`, `/notifications/*`, `/events/stream` (SSE), `/search/*`, `/print-templates/*`, `/print/render|pdf/{doc_type}/{id}` |
| Audit & Platform | `/audit-logs`, `/support-access/*`, `/platform/tenants/*`, `/platform/onboarding`, `/platform/support-access`, `/platform/audit-logs`, `/platform/health` |

## Configuration

API, worker and scheduler read the same variables.

| Variable | Required | Default |
|---|---|---|
| `DATABASE_URL` | yes | API: `nexus_api` role; worker/scheduler: `nexus_worker` role |
| `REDIS_URL` | yes | |
| `TENANT_DATABASE_URL` | worker | tenant (`nexus_app`) login for import/export jobs; locally `nexus_api` |
| `APP_BASE_URL` | staging/production | `http://localhost:5173`. Web origin used in emailed links (invitations); https outside local |
| `STORAGE_SIGNING_KEY` | staging/production | base64 of at least 32 bytes; signs file upload/download links |
| `STORAGE_DRIVER` / `STORAGE_DIR` | | `local` / `var/files` |
| `APP_ENV` | | `local` (`local`, `test`, `staging`, `production`) |
| `HTTP_ADDR` | | `:8080` |
| `METRICS_ADDR` | | none (off). Prometheus scrape listener for `/metrics` (API and worker), e.g. `:9090`; keep it on an internal network. Alert rules: `deploy/monitoring/alerts.yml` |
| `CORS_ALLOWED_ORIGINS` | | none (comma-separated; https required in staging/production) |
| `TRUSTED_PROXIES` | | none. CIDRs allowed to set `X-Forwarded-For` (the reverse proxy in front of the API) |
| `AUTH_JWT_SEED` | staging/production | generated in local/test. Base64 of exactly 32 bytes (Ed25519 seed) |
| `AUTH_JWT_KEY_ID` | | `k1` |
| `AUTH_JWT_PREVIOUS_SEED`, `AUTH_JWT_PREVIOUS_KEY_ID` | | none. During a key rotation: the old seed and id, still accepted for verification. Remove them once one `AUTH_ACCESS_TTL` has passed |
| `AUTH_OTP_SECRET` | staging/production | generated in local/test. Base64 of at least 32 bytes |
| `AUTH_ACCESS_TTL` | | `15m` (max `1h`) |
| `AUTH_COOKIE_SECURE` | | `false` in local/test, else `true` |
| `MAIL_DRIVER` | | `log` in local/test (only allowed there), else `smtp` |
| `MAIL_FROM`, `SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD` | `SMTP_HOST` with smtp | |
| `LOG_LEVEL` / `LOG_FORMAT` | | `info` / `json` |
| `DB_MAX_CONNS` | | `20` |
| `REQUEST_TIMEOUT` / `SHUTDOWN_TIMEOUT` | | `30s` / `30s` |
| `FCM_CREDENTIALS_FILE` | push in staging/production | none (push off). Path to a Google service-account JSON key with the Firebase Messaging scope; the worker mints and refreshes access tokens from it |
| `FCM_PROJECT_ID` | | taken from the key file |
| `FCM_ENDPOINT` / `FCM_ACCESS_TOKEN` | | none. Local testing against a fake FCM endpoint only |

Invalid configuration stops the process at startup with a list of every problem.
