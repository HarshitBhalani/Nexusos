# 02 — System Architecture

## Runtime components

```mermaid
flowchart LR
  subgraph Client
    WEB[React SPA / PWA]
    SW[Service Worker<br/>FCM + asset cache]
  end
  subgraph Edge
    LB[Reverse proxy / TLS<br/>Caddy or cloud LB]
  end
  subgraph Backend[Go binaries - one codebase]
    API[api<br/>HTTP + SSE]
    WRK[worker<br/>Asynq consumers]
    SCH[scheduler<br/>cron + outbox relay]
  end
  PG[(PostgreSQL<br/>source of truth)]
  RD[(Redis<br/>queues, pub/sub, rate limits, cache)]
  S3[(S3-compatible storage<br/>logos, imports, exports, PDFs)]
  MAIL[SMTP provider]
  FCM[Firebase Cloud Messaging]

  WEB -->|HTTPS JSON| LB --> API
  WEB -->|SSE| LB
  API --> PG
  API --> RD
  API -->|presigned URLs| S3
  SCH -->|outbox poll| PG
  SCH -->|enqueue| RD
  WRK --> RD
  WRK --> PG
  WRK --> S3
  WRK --> MAIL
  WRK --> FCM
  RD -->|pub/sub fan-out| API
  SW <-- FCM
```

One Go module, three entry points (`cmd/api`, `cmd/worker`, `cmd/scheduler`). All share the same `internal/` packages and migrations.

## Core patterns

### 1. Request pipeline
`RequestID → Recover → Logger/Tracing → CORS → RateLimit → Auth → Tenant → (Branch) → Permission → Handler → Service → Repo (tx with tenant context)`

### 2. Transactional outbox
Any business change that others must react to writes an `outbox_events` row **in the same transaction**. The scheduler's relay polls unsent rows (`FOR UPDATE SKIP LOCKED`), enqueues Asynq jobs and publishes to Redis, then marks them sent. Consumers are idempotent (keyed on event ID). This guarantees no notification/job without a committed change, and no committed change without its event.

### 3. Idempotency
Critical POST endpoints accept `Idempotency-Key`. The key + tenant + user + route + request hash is stored with the response for 24h. A replay returns the stored response; a same key with a different body returns `409 IDEMPOTENCY_KEY_REUSED`.

### 4. Concurrency
- Optimistic: `version` column on mutable aggregates (orders, invoices, customers, products). Updates send `If-Match`/`version`; mismatch → `409 CONFLICT`.
- Pessimistic: `SELECT … FOR UPDATE` for stock balances, number series, order transfers, payment allocation.
- Lock ordering rule: always lock in order **order → invoice → stock balances (sorted by product_id)** to avoid deadlocks.

### 5. Real-time
Notifications are written to Postgres, then an event is published on Redis channel `t:{tenant_id}`. Each API instance holds SSE connections and filters events per user/branch. Reconnects send `Last-Event-ID`; the server replays from `notifications`/`realtime_events` where `seq > last_id`.

### 6. Background jobs (Asynq queues)
`critical` (emails/OTP), `default` (notifications, FCM), `bulk` (imports, exports, reports, PDFs). Every job payload carries `tenant_id` and `actor_user_id`; the worker opens a tenant-scoped tx exactly as the API does.

### 7. Files
Client requests presigned upload URL → uploads directly to S3 → confirms via API. Keys: `tenants/{tenant_id}/{kind}/{uuid}`. Downloads via short-lived presigned GET after a permission check. No public buckets.

**As built (Phase 3E):** storage sits behind `storage.Store` (`Put`/`Open`/`Delete`). The only driver so far is `local`, a directory written by atomic rename (`STORAGE_DIR`, a shared volume in compose). The S3 driver follows when a deployment needs it; no MinIO container runs locally. Without S3, "presigned" URLs are HMAC-signed tokens from the API (`/api/v1/files/content/{token}`, 5 minutes, bound to the operation, key, exact size and content type; `STORAGE_SIGNING_KEY`, required outside local). Confirm checks the real content: images are decoded and re-encoded (strips EXIF), import files must sniff as CSV/XLSX. Import and export files are visible only to the user who created them.

## Environments

| Env | Purpose | Data |
|---|---|---|
| local | Docker Compose: postgres, redis, migrate, api, worker, scheduler, web (files use the `local` storage driver on a volume; email uses the `log` driver) | Seed script |
| test | Local compose or CI service containers (Postgres, Redis); each integration run creates and drops its own database | Per-run DB |
| staging | Mirrors prod infra | Anonymised/synthetic |
| production | Managed PG + Redis, containers behind LB | Real |

Config is 12-factor via env vars, validated at startup (fail fast). Secrets never in images or the frontend bundle; frontend only receives `VITE_*` public config (API URL, Firebase public config).

## Observability
- Logs: `slog` JSON with `request_id`, `tenant_id`, `user_id`, `trace_id`. PII and secrets redacted.
- Traces/metrics: OpenTelemetry SDK → OTLP collector (Grafana stack / any OTLP backend).
- Key metrics: HTTP latency/error by route, DB pool stats, Redis health, SSE connection count, Asynq queue depth/failures, FCM failures, import/export failures.
- Health: `/healthz` (liveness), `/readyz` (PG + Redis reachable, migrations at expected version).

## Scaling path
API is stateless (SSE state is per-connection, fan-out via Redis), so horizontal scale is adding instances. Reports read from a PG read replica once load requires it. Search can move to OpenSearch later behind the same `search` module interface.
