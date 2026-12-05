# 03 — Frontend Architecture

## Stack
React 19 · TypeScript (strict, `noUncheckedIndexedAccess`) · Vite · Ant Design v5 · TanStack Query v5 · Zustand · React Router (data router) · React Hook Form + Zod · Axios · Day.js · decimal.js · react-i18next · Firebase Web SDK · Vitest + Testing Library · Playwright (E2E) · MSW for API mocking in tests.

ESLint bans `any` (`@typescript-eslint/no-explicit-any: error`), floating promises, and direct `fetch`/`axios` imports outside `services/api`.

## Folder structure

```
web/src/
  app/
    router/          route tree, lazy routes, route metadata (permission, workspace, breadcrumb)
    providers/       QueryClient, Theme, i18n, Auth, Realtime providers
    layouts/         AppShell, AuthLayout, OnboardingLayout, PlatformLayout, PrintLayout
    guards/          RequireAuth, RequireTenant, RequireOnboarded, RequirePermission
  modules/<feature>/
    api/             typed endpoint functions + query keys + query/mutation hooks
    components/      feature components (small, presentational where possible)
    pages/           route components (compose hooks + components)
    schemas/         Zod schemas (form + response parsing)
    model/           pure business helpers (e.g. cart totals) — unit tested
    index.ts         public surface of the module
  components/        design-system wrappers: common, forms, tables, feedback, navigation, overlays
  services/
    api/             axios instance, interceptors, error normaliser, idempotency helper
    sse/             EventSource client with backoff + Last-Event-ID
    firebase/        FCM init, token registration
  stores/            Zustand: ui (sidebar, workspace), session (access token in memory), pos-cart
  hooks/  types/  utils/  constants/  styles/ (tokens.css, print.css)
```

Rule: a module may import from `components/`, `services/`, `hooks/`, `utils/` and other modules' `index.ts` only — never another module's internals.

## State split

| Kind | Where |
|---|---|
| Server data (lists, entities) | TanStack Query. Query keys include `tenantId` + `branchId` so switching tenants never shows stale data; on tenant switch `queryClient.clear()`. |
| Access token | Zustand in memory only (never localStorage). Refresh token is an httpOnly cookie. |
| UI state (sidebar collapsed, active workspace, modals) | Zustand; persisted prefs synced to backend `/me/preferences`. |
| POS cart | Zustand + sessionStorage (survives refresh, not tab close) with an idempotency key per checkout attempt. |
| Form state | React Hook Form + Zod resolver. |
| Filters / pagination / sort | URL search params (deep-linkable, back/forward safe). |

## API layer
- One Axios instance; request interceptor adds `Authorization`, `X-Request-ID`, `X-Branch-ID` (a *hint* — backend validates).
- Response interceptor: on `401 TOKEN_EXPIRED` → single-flight refresh → retry once. Any other 401 → session recovery screen. 403/404/409/422/429/5xx are mapped into a typed `ApiError` and **never** redirect to login.
- Responses parsed with Zod in dev/test (strict) to catch contract drift.
- Types generated from `api/openapi.yaml` via `openapi-typescript` → `types/api.gen.ts`.
- Obsolete requests cancelled via TanStack Query `signal`.

## Design system
- **Tokens** in `styles/tokens.css` as CSS variables (light/dark) and mirrored into AntD `ConfigProvider` theme tokens (`colorPrimary`, `borderRadius`, `fontFamily`, etc.).
- **Identity:** NexusOS uses its own palette (deep indigo primary, teal accent, warm neutrals), Inter for UI, tabular numerals for money, 8px spacing grid, 10px radius. No visual borrowing from any reference product.
- **Wrappers:** `NxButton`, `NxPageHeader`, `NxDataTable`, `NxFilterBar`, `NxMoney`, `NxStatusBadge`, `NxEmpty`, `NxErrorState`, `NxDrawerForm`, `NxConfirm` — thin wrappers over AntD that enforce conventions. Don't wrap components we don't customise.
- Theme: light / dark / system, stored on backend, applied before first paint via inline script reading a cached value.

## Routing
URL shape: `/t/:tenantSlug/:workspace/...` e.g. `/t/shree-sweets/bulk/orders/123`. Tenant and workspace live in the URL so back/forward, refresh and deep links all work. Platform admin: `/platform/...`. Public: `/login`, `/register`, `/verify`, `/invite/:token`, `/reset-password`. Each route declares `{ permission, workspace, breadcrumb, tour }` metadata consumed by guards, sidebar and breadcrumbs.

## Error handling
- Root + route-level `errorElement` and React Error Boundaries; no blank screens.
- Error pages: 401, 403, 404, 408, 429, 500, 502, 503, network, offline — each with title, explanation, retry/back/dashboard actions and `request_id`.
- `useOnlineStatus` + API heartbeat drive a global offline banner; POS switches to a read-only offline screen (C4).

## Real-time
`RealtimeProvider` opens one SSE connection per tab (leader election via BroadcastChannel to avoid N connections per browser), exponential backoff with jitter, `Last-Event-ID` resume, dedupe by event ID, and routes events to: notification store, query invalidation (`orders`, `stock`), toasts.

## Tables
`NxDataTable` built on AntD Table: columns declare `sortable` explicitly (matched to backend allowlist), server pagination, column visibility/order/width persisted per user + table ID, saved views, row selection + bulk action bar, sticky header, loading/empty/error states. Cursor-based `useInfiniteQuery` variant for selectors and feeds.

**As built (3F)** in `src/components/tables/`:
- `listState.ts` (pure, unit-tested) reads and writes the list state in the URL using the API's own parameter names (`page`, `page_size`, `sort`, `q`, filters). Any change except paging goes back to page 1. A saved view stores the URL query without `page`, with keys sorted, so the active view is recognised by comparing strings. `useListState(spec)` wraps it for a page.
- `NxDataTable` takes `NxColumn`s (`key`, `title`, `render`, optional `sortKey` that must be in the server's sort allowlist, `hideable`, `defaultHidden`). If a filter leaves the URL on a page past the end, it moves to the last page.
- `NxFilterBar` has a debounced search (300 ms, `searchable={false}` when the endpoint has no `q`), `FilterSelect` (multiple values comma-separated) and "Clear filters". `ArchiveScopeSelect` maps live/all/archived to `include_archived` / `archived`.
- `useTablePreferences(tableKey)` uses `GET|PUT /me/tables/{table_key}` per user and tenant, saving optimistically and rolling back on error. `ColumnSettings` shows, hides and reorders columns, and can reset them. `SavedViews` saves, replaces, applies and deletes views.
- Not built yet: column resizing (widths are stored but nothing sets them), and a page that uses row selection (the bulk bar exists).

## Printing
`PrintLayout` route renders a document with `print.css` (`@page` sizes for A4 portrait/landscape, 58mm, 80mm) in a hidden iframe → `window.print()`. Server PDFs for invoices/statements/exports. No silent printing claims.

## Testing
Vitest + Testing Library for components and `model/` logic; MSW for API; Playwright for E2E (see doc 13).
