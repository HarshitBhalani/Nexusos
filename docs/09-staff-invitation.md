# 09 — Staff Invitation & Staff Onboarding Flow

## Flow

```mermaid
sequenceDiagram
  participant A as Owner/Admin
  participant API
  participant W as Worker
  participant S as Staff member
  A->>API: POST /team/invitations {email, role_ids, branch_ids | all_branches}
  API->>API: check team.invitation.create, roles exist in tenant,<br/>branches within inviter's own scope,<br/>no privilege escalation (can't grant perms you lack)
  API->>API: tx: insert invitation(token_hash, expires 7d), audit, outbox
  W->>S: email with link /invite/{token}
  S->>API: GET /invitations/{token} (public)
  API-->>S: {tenant name, inviter, role names, email (masked), requires_account}
  alt New user
    S->>API: POST /invitations/{token}/accept {name, password}
    Note over API: email ownership proven by link possession
  else Existing user
    S->>API: login, then POST /invitations/{token}/accept (authenticated, email must match)
  end
  API->>API: tx: lock invitation FOR UPDATE; must be pending & unexpired<br/>create/activate membership, roles, branches<br/>invitation → accepted; audit; outbox(member_joined)
  API-->>S: session for that tenant → welcome screen → role tour
  W->>A: notification "X joined"
```

## Rules
- Token: 256-bit random, only the hash stored, 7-day expiry, single use.
- One pending invitation per (tenant, email). Re-inviting = resend (new token, old one invalidated, cooldown 60s, max 5/day).
- Revoke: `pending → revoked`; link shows "invitation no longer valid".
- Accepting when already a member → invitation marked accepted, no duplicate membership (UNIQUE(tenant_id, user_id)).
- Email mismatch for logged-in user → 403 with option to log out and continue.
- **No privilege escalation:** an inviter cannot assign roles that include permissions they don't hold, nor branches outside their scope. Only Owner can invite another Owner.
- **Manual add (no email):** for staff without email (e.g., delivery drivers), Admin can create a user with a username + temporary password that must be changed on first login. Behind permission `team.member.create_direct`. Audited.

**As built (Phase 4B/4D):**
- The token never appears in an API URL: the web route is `/invite/:token`, and the page sends the token in the body of `POST /invitations/preview`, `/invitations/accept` (new account; signs in) or `/invitations/join` (signed in; the email must match, else `INVITATION_EMAIL_MISMATCH`, with a sign-out button on the page). An existing user who isn't signed in goes to `/login?next=/invite/…` and comes back.
- Resend rotates the token and extends the expiry; 60 s cooldown and at most 5 sends per invitation (`INVITATION_SEND_LIMIT`; revoke and invite again).
- Joining as an active or suspended member → `409 ALREADY_MEMBER`; a removed member is reactivated with the invitation's roles and branches.
- Manual add (no email) is **deferred**: it needs username sign-in.

## Member management
- `GET /team/members` — list with roles, branches, status, last active.
- Change roles/branches → bumps `perms_v` so active sessions pick it up within one request.
- Suspend → membership `suspended`, all sessions for that tenant lose access immediately (cache invalidation).
- Remove → membership `removed`; historical records keep the user reference.
- Last Owner cannot be removed/demoted.

**As built:** `PATCH /team/members/{id}` takes roles, branches and `version` (optimistic lock). The account owner (`tenants.owner_user_id`) and your own membership can't be changed there, and members holding permissions you lack can't be managed (`MEMBER_OUTRANKS_YOU`).

## Staff first-login experience
1. Welcome screen showing tenant, role, branches.
2. Set preferences (theme, language) — optional.
3. Role tour auto-starts (doc 08), skippable, resumable.
4. Owner/Admin see the invitation's status change to *Accepted* and the checklist item ticks.

**As built (Phase 4E):** after accepting, the invitee lands on the business dashboard, where the welcome card offers the tour for that workspace (steps limited to what their role can use). There is no separate preferences step; theme is in the header.
