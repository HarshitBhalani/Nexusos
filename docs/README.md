# NexusOS — Phase 0 Design Documents

Status: **Locked: decisions C1–C6, A1–A10, rules R1–R10 · Q1 resolved as R10. Phase 0 complete; production release subject to GST sign-off (R8)** · Last updated: 2026-12-04

These documents define NexusOS before any code is written. Phase 1 starts only after they are approved.

| # | Document | Purpose |
|---|---|---|
| 00 | [Decisions & Assumptions](00-decisions.md) | Confirmed business rules and documented assumptions. **Read first.** |
| 01 | [Product Requirement Breakdown](01-product-requirements.md) | Modules, V1 scope, explicit non-goals |
| 02 | [System Architecture](02-system-architecture.md) | Runtime components, data flow, cross-cutting patterns |
| 03 | [Frontend Architecture](03-frontend-architecture.md) | React app structure, state, design system, routing |
| 04 | [Backend Architecture](04-backend-architecture.md) | Go modular monolith, layering, transactions, jobs |
| 05 | [Database ER Design](05-database-er.md) | Entities, relationships, constraints |
| 06 | [Tenant Isolation Strategy](06-tenant-isolation.md) | Defence-in-depth isolation |
| 07 | [Authentication & RBAC](07-auth-rbac.md) | Tokens, sessions, permissions |
| 08 | [Tenant Self-Onboarding Flow](08-tenant-onboarding.md) | Registration → wizard → launch |
| 09 | [Staff Invitation Flow](09-staff-invitation.md) | Invite → accept → role-based tours |
| 10 | [API Structure & Endpoint Plan](10-api-plan.md) | Conventions and endpoint catalogue |
| 11 | [Module Dependency Map](11-module-dependencies.md) | Who may call whom |
| 12 | [Implementation Roadmap](12-roadmap.md) | Phases 0–11 with exit criteria |
| 13 | [Testing Strategy](13-testing-strategy.md) | Unit, integration, isolation, E2E |
| 14 | [Security Checklist](14-security-checklist.md) | Gate checklist per phase and release |

Diagrams use Mermaid (renders on GitHub and in VS Code with a Mermaid extension).
