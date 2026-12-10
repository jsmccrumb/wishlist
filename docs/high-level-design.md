# High-Level Design: Wishlist

## Problem

Sharing gift wish lists with family and friends over group chats, spreadsheets, or public registries creates two recurring failures: shoppers accidentally buy duplicate gifts because claims are invisible or uncoordinated, and recipients see who claimed what (or even *whether* an item was claimed), spoiling the surprise. Meanwhile, when a recipient edits or removes a wish list item after someone has already claimed or purchased it, shoppers rarely learn about the change in time.

## Approach

Wishlist is a private, server-rendered web application built with Go, HTMX, Tailwind CSS, and Neo4j that enforces strict role-based visibility and atomic gift claiming:

- **Authenticated access, admin approval & invite-link ACLs:** All application routes require an authenticated session. Signed-out visitors see only Login, Sign-Up, and password-reset / magic-link pages. The first user to sign up is automatically bootstrapped as an `APPROVED` `ADMIN`; every subsequent signup starts as `PENDING` (provisional). Provisional users can build and edit their own wish lists, but cannot share invite links, redeem invites, or view/claim other users' lists until approved by an admin. Visiting `/invite/{token}` while signed out preserves `?next=/invite/{token}` across login/sign-up; once an `APPROVED` user authenticates, `/invite/{token}` grants an explicit `WL_CAN_VIEW` edge in Neo4j.
- **Role blindness at the query boundary:** Personal list owners (`hide_claims: true`) never see claim statuses, claim counts, or shopper identities on their own lists. Separate store projections ensure owner responses physically omit claim data rather than hiding it in templates. Managed/proxy lists (e.g., for children) may be created with `hide_claims: false`, immutable after creation.
- **Atomic claiming & out-of-band HTMX updates:** Clicking **Claim this gift** claims an item inside a serialized write transaction that acquires a node lock on the target `:WL_Item` (`SET i._lock = timestamp()` in Neo4j; mutex-serialized in `GraphStore`), verifies `WL_CAN_VIEW` authorization, list membership, `owner_deleted_at IS NULL`, and no existing active claim (`active_claims == 0`), snapshots `notes_at_claim`, and returns HTMX out-of-band (OOB) swaps to move items into the shopper's **"Gifts I've Claimed"** drawer—or show an *"Already claimed by someone else"* toast on contention. Shoppers track each claimed item through three states: **`in_cart`**, **`bought`**, and **`wrapped`**.
- **Note-change, priority & removal resilience:** Core item fields (`title`, `url`) are immutable after creation; owners edit `notes` inline, toggle `high_priority` via a clickable star (`★` / `☆`), and soft-delete items via `owner_deleted_at`. Existing claimers retain visibility of owner-removed items (badged *"Removed by owner"*) and receive a *"Notes updated since you added this"* badge whenever `item.notes <> claim.notes_at_claim`.
- **Website-wide user theming:** Curated themes (*Minimal*, *Festive*, *Botanical*, *Midnight*) are stored per-user (`:WL_User.theme`) and managed via a header settings gear (`⚙️`), driving `[data-theme="..."]` CSS custom properties on `<body>` so every page and HTMX partial inherits the user's active theme automatically.

## Target Users

- **Personal List Owners:** Individuals maintaining personal wish lists (`hide_claims: true`) who want to add items, refine notes, share/pause/revoke invite links, and customize list themes without ever seeing who claimed their gifts or whether items are claimed.
- **Managed / Proxy List Managers:** Parents or caretakers maintaining lists on behalf of dependents (`hide_claims: false`) who need visibility into claim statuses and shopper identities to coordinate gifts.
- **Gift Shoppers:** Invited friends and family (`WL_CAN_VIEW`) browsing one or more recipients' lists, claiming gifts, tracking purchases on an aggregated **"Gifts I've Claimed"** checklist, and receiving alerts when an owner updates notes or removes a claimed item.

## Goals

- Prevent duplicate gift purchases through atomic claim locking (`active_claims == 0`) even under concurrent shopper clicks.
- Guarantee zero claim leakage to personal list owners (`hide_claims: true`) across HTML, HTMX partials, and HTTP responses.
- Keep shoppers informed of post-claim changes (*"Notes updated since you claimed this"* and *"Removed by owner"* badges) and support unclaiming and private `purchased` tracking.
- Give list owners full control over sharing: toggle `invites_enabled`, regenerate `invite_token`, and audit/revoke individual `WL_CAN_VIEW` users.
- Verify all user flows end-to-end in a real Firefox browser via a pure-Go `godog` + `playwright-go` suite against an isolated `-no-env` server.

## Non-Goals

- **Public anonymous wish lists:** Every list, dashboard, and invite link requires an authenticated session.
- **In-app messaging or price tracking:** Wishlist coordinates gift claiming and fulfillment status, not chat threads or external retailer scraping.
- **Direct editing of immutable item fields:** Changing an item's `title` or `url` requires removing the item and adding a new one so existing claimers are never silently misled about what they claimed.

## Tenets

- **Role blindness at the query boundary.** Never project claim counts, claim statuses, or claimer identities into personal-list owner structs or templates (`hide_claims = true`); enforce blindness in the store projection rather than relying on UI hiding.
- **Server-rendered HTML over client state.** Prefer HTMX round-trips, OOB swaps, and server-owned state over client-side JavaScript state, even at the cost of an extra network hop.
- **Explicit state over implicit deletion.** Preserve item removal state (`owner_deleted_at`) and claim-time snapshots (`notes_at_claim`) rather than hard-deleting items or overwriting shared context.

## System Design

### High-Level Architecture

```mermaid
flowchart LR
    Browser["Browser (HTMX + CSS Variables)"]
    Server["Go HTTP Server (net/http + html/template)"]
    Neo4j[("Neo4j Graph DB (Primary Store)")]
    MemStore[("In-Memory GraphStore (-no-env / Dev Fallback)")]
    Mail["MailSender (SMTP / Dev Outbox)"]

    Browser <-->|"HTTP / HTMX (CSRF + no-store)"| Server
    Server <-->|"Bolt / Cypher (WL_ prefix)"| Neo4j
    Server -.->|"Ephemeral fallback (-no-env or unset NEO4J_*)"| MemStore
    Server -->|"Magic link / Password reset"| Mail
```

- **Persistence & Fallback:** Neo4j is the primary persistent store, using `WL_` node/relationship prefixes and `wl_` constraint prefixes to allow safe multi-tenancy on a shared Neo4j host. When `-no-env` is passed (or all three `NEO4J_URI`, `NEO4J_USER`, `NEO4J_PASSWORD` are unset in local dev), the server falls back to a mutex-serialized in-memory `GraphStore` with a startup warning. Partial Neo4j configuration or an unreachable configured Neo4j instance fails fast on startup. Both `Neo4jStore` and `GraphStore` implement a shared `store.Store` interface verified by a common contract and concurrency test suite.
- **Deployment & Sub-Path Routing:** The Go server supports optional sub-path mounting via `BASE_PATH` (defaulting to `/`) so it can run behind a reverse proxy alongside other apps; all routes, redirects, cookie paths, static asset URLs, and HTMX attributes resolve relative to `BASE_PATH`.
- **Mail Delivery & Dev Outbox:** Password-reset and magic-link emails are dispatched through a `MailSender` interface. When SMTP settings are configured, `MailSender` sends real email; when unset or running with `-no-env`, a `DevOutbox` records messages in memory and logs links, exposing a `-no-env`-only `/dev/outbox` inspection endpoint so automated E2E tests can retrieve magic-link and reset URLs in Firefox.
- **Security & Caching:** Passwords are hashed with Argon2id. Sessions use `HttpOnly`, `SameSite=Lax` cookies (`Secure` enabled when served over HTTPS or `COOKIE_SECURE=true`, disabled for plain-HTTP local/`-no-env` E2E runs). Authenticated mutating requests validate a per-session CSRF token (via `X-CSRF-Token` header for HTMX and hidden form field for standard `<form>` POSTs); unauthenticated mutating routes (`/login`, `/signup`, `/forgot-password`, `/reset-password`) validate a `SameSite=Lax` double-submit CSRF cookie + hidden form field. All authenticated routes return `Cache-Control: no-store` and `Vary: HX-Request`.

### Core Graph Model

```mermaid
erDiagram
    WL_User ||--o{ WL_WishList : "WL_OWNS"
    WL_User ||--o{ WL_WishList : "WL_CAN_VIEW {granted_at, via_token}"
    WL_User ||--o{ WL_WishList : "WL_REVOKED {invite_token, revoked_at}"
    WL_WishList ||--o{ WL_Item : "WL_CONTAINS"
    WL_User ||--o{ WL_Claim : "WL_CLAIMED {id, claimed_at, status, notes_at_claim}"
    WL_Claim }o--|| WL_Item : "target"
```

*(In Neo4j, cart claims are stored directly as the relationship `(:WL_User)-[:WL_CLAIMED {id, claimed_at, status, notes_at_claim}]->(:WL_Item)` where `status` is `"in_cart"`, `"bought"`, or `"wrapped"`.)*

- **`:WL_User`**: `id` (UUID), `username` (trimmed; `username_key` lowercased unique), `password_hash`, `role` (`ADMIN` | `USER`), `status` (`APPROVED` | `PENDING`), `theme` (`minimal`, `festive`, `botanical`, `midnight`, default `minimal`), `created_at`.
- **`:WL_WishList`**: `id` (UUID), `title`, `hide_claims` (always `true`), `invite_token` (unique URL-safe random token), `invites_enabled` (boolean, default `true`), `created_at`, `updated_at`.
- **`:WL_Item`**: `id` (UUID), `title`, `url` (optional), `notes` (optional), `high_priority` (boolean, default `false`), `position` (int, for deterministic ordering), `created_at`, `updated_at`, `owner_deleted_at` (nullable datetime), `_lock` (transient timestamp used for Neo4j write-transaction serialization).
- **Sessions & Auth Tokens:** Stored in `store.Store` (`:WL_Session`, `:WL_AuthToken` with expiration and single-use consumption) so session revocation and magic-link/password-reset flows work identically in `Neo4jStore` and `GraphStore`.

### Application Views & Layout

- **Auth Pages (`/login`, `/signup`, `/forgot-password`, `/reset-password`):** Unauthenticated views supporting `?next=/invite/{token}` safe-relative-path preservation and magic-link / password-reset flows.
- **My Wish Lists (`/`, `/lists/{id}`):** Auto-creates a personal *"My Wish List"* (`hide_claims: true`) on user signup, supports creating additional personal or managed/proxy lists (`hide_claims: false`), adding items, reordering (`position`), inline `notes` editing, soft-deleting items, copying the invite link, and opening the **Settings Drawer** (theme selector, `invites_enabled` toggle, regenerate `invite_token`, and `WL_CAN_VIEW` access audit/revocation). On `hide_claims: true` lists, owners see no claim data; on `hide_claims: false` managed/proxy lists, the owner sees claim statuses and claimer identities alongside each item.
- **Shopping (`/shopping`):** Lists all `WL_WishList`s connected via `WL_CAN_VIEW` and an aggregated **"Gifts I've Claimed"** checklist grouped by recipient, showing `in_cart` / `bought` / `wrapped` fulfillment controls, *"Notes updated since you added this"*, *"Removed by owner"*, and *"Access revoked"* badges where applicable.
- **Shopper List View (`/lists/{id}` for `WL_CAN_VIEW`):** Displays available items (where `owner_deleted_at IS NULL` and `active_claims == 0`) and a **"Gifts I've Claimed"** drawer (`#claimed-drawer`) updated via HTMX OOB swaps.
- **Admin User Approval (`/admin/users`, `/admin/pending-badge`):** Admins review and approve `PENDING` users. The navigation header displays a live pending-user badge for admins whenever pending users exist, refreshing via HTMX whenever the browser window/tab regains focus (`focus from:window` / `visibilitychange`).

### Design Tree Segments (`docs/intent/`)

| Segment Folder | Prefix | Responsibility |
|---|---|---|
| `docs/intent/store/` | `STORE` | `store.Store` interface, `Neo4jStore` (`WL_` labels/rels, `wl_` constraints/indexes), mutex-serialized `GraphStore` fallback, and the shared contract & concurrency test suite. |
| `docs/intent/auth/` | `AUTH` | Registration, login, Argon2id hashing, sessions, pre-auth & session CSRF, `no-store` caching, safe `?next=` redirect, magic-link / password-reset tokens, and `MailSender` (`SMTP` / `DevOutbox`). |
| `docs/intent/lists/` | `LIST` | Wish list CRUD, `WL_OWNS` & `hide_claims` rules, item creation/reordering/inline-notes/soft-delete, `/invite/{token}` validation & `WL_CAN_VIEW` creation, and list settings/revocation. |
| `docs/intent/claims/` | `CLAIM` | Role-blind visibility matrix, atomic claim locking (`_lock` + `WL_CAN_VIEW` + capacity check), OOB claim/unclaim swaps, `notes_at_claim` diffing, `purchased` toggle, "Shopping For" / "My Claimed Gifts", and revocation claim cleanup. |
| `docs/intent/ui/` | `UI` | App shell, embedded static assets, `[data-theme]` CSS-variable theming, HTMX conventions, `BASE_PATH` & server startup config (`-no-env`, store selection), and styled error pages. |
| `docs/intent/e2e/` | `E2E` | Pure-Go `godog` + `playwright-go` BDD suite exercising full multi-user browser workflows in Firefox against an isolated `-no-env` server. |

## Key Design Decisions

| Decision | Choice | Alternatives Considered | Rationale |
|---|---|---|---|
| **Dual `store.Store` with `-no-env` fallback** | `Neo4jStore` (primary, `WL_` prefix) + mutex-serialized `GraphStore` (activated by `-no-env` or unset `NEO4J_*`), sharing a contract/race test suite. | Neo4j-only (requiring live Neo4j for all tests); embedded SQLite secondary store. | Keeps `godog` + Firefox E2E tests fast, isolated, and dependency-free while preserving exact graph/locking parity with Neo4j and failing fast on partial/broken Neo4j config. |
| **Immutable `hide_claims` on list creation** | `hide_claims` is set at list creation (`true` for personal lists, `false` optional for managed/proxy lists) and cannot be toggled afterward. | Allowing owners to toggle `hide_claims` anytime; omitting proxy lists entirely. | Supports managed/kids' lists without creating a privacy loophole where a personal list owner toggles blindness off to peek at claims. |
| **Revocation handling for bought/wrapped items & invite token blocking** | Atomic `RevokeAccess` deletes `WL_CAN_VIEW`, records `WL_REVOKED {invite_token}` for the list's current token, deletes unbought (`in_cart`) `WL_CLAIMED` edges, and retains `bought`/`wrapped` claims—flagging *"Access revoked"* only on the revoked shopper's cart. | Deleting bought/wrapped claims (risking duplicate buys); allowing revoked users to immediately rejoin via the same invite link. | Protects remaining shoppers from buying duplicates of already-bought gifts, keeps the owner blind, and prevents revoked users from re-entering until the owner regenerates the invite link. |
| **Embedded pre-compiled Tailwind CSS & HTMX** | Build-time compiled Tailwind CSS (with `[data-theme]` CSS custom properties) and vendored `htmx.min.js` embedded via `go:embed`. | Loading Tailwind/HTMX from external CDNs at runtime. | Guarantees deterministic offline rendering in Firefox E2E tests and local deployments without external network dependencies. |
| **Conditional `Secure` cookie flag** | Enable `Secure` on session/CSRF cookies when served over HTTPS or `COOKIE_SECURE=true`; allow plain HTTP only for local/`-no-env` dev & E2E runs. | Unconditional `Secure=true` (breaks plain-HTTP `localhost` Firefox E2E). | Preserves production cookie security while allowing isolated `http://localhost` Firefox E2E tests to exercise real cookie/auth flows. |

## Success Metrics

- **Zero claim leakage:** Owner HTTP responses and HTML for `hide_claims: true` lists contain zero claim statuses, claim counts, or claimer identities across all item states.
- **Zero duplicate claims under contention:** Concurrent claim requests on a `quantity = 1` (or `N`) item never exceed `item.quantity` active claims in either `GraphStore` or `Neo4jStore`.
- **State-transition accuracy:** Owner note edits trigger *"Notes updated since you claimed this"* for existing claimers; owner soft-deletes trigger *"Removed by owner"* only for existing claimers; unclaiming an owner-removed item hides it everywhere.
- **Deterministic Firefox E2E pass:** The `godog` + `playwright-go` suite passes end-to-end in headless Firefox against `-no-env` with zero flakes.

## References

- [AGENTS.md](../AGENTS.md) — Project Go conventions and Linked-Intent Development rules.
- [SPEC.md](../SPEC.md) — Initial product specification.
