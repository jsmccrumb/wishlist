---
parent: high-level-design
prefix: UI
---
# UI Shell, Theming & Server Configuration

## Context and Design Philosophy

Wishlist is server-rendered using Go `html/template`, HTMX, and CSS with custom properties. Themes are stored per-user (`:WL_User.theme`, defaulting to `minimal`) and applied via `[data-theme="..."]` on `<body>` so the entire website—including `/lists/{id}`, `/shopping`, `/admin/users`, and HTMX fragments—inherits the user's active theme automatically.

## Server Startup & Configuration

- **CLI Flags:** `-no-env` skips reading `.env` and forces `GraphStore` + `DevOutbox` (with `/dev/outbox` enabled) for isolated local runs and E2E testing.
- **Environment Variables:**
  - `LISTEN_ADDR` (default `:8080`)
  - `BASE_PATH` (default `/`; normalized to start with `/` and have no trailing slash except `/`; empty string normalizes to `/`. A `pathPrefix` helper returns `""` when `BASE_PATH == "/"`, else `BASE_PATH`, so `<pathPrefix>/...` never produces `//...`.)
  - `BASE_URL` (optional external origin, e.g. `https://example.com`; falls back to request scheme + `Host` for invite/email URLs)
  - `NEO4J_URI`, `NEO4J_USER`, `NEO4J_PASSWORD` (all-or-nothing; partial or unreachable fails fast)
  - `COOKIE_SECURE` (optional explicit boolean `true`/`false` override; when unset, defaults to `true` if `r.TLS != nil`, `X-Forwarded-Proto: https`, or `BASE_URL` starts with `https://`, and `false` otherwise)
  - `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASS`, `SMTP_FROM` (optional; falls back to `DevOutbox` when `SMTP_HOST` is unset)
- **Embedded Static Assets:** `htmx.min.js` and pre-compiled `app.css` served from `<pathPrefix>/static/` via `go:embed` with zero runtime CDN requests.

## Theming (`[data-theme="..."]`)

Five curated themes are defined via CSS custom properties (`--bg-canvas`, `--bg-surface`, `--text-ink`, `--text-muted`, `--accent`, `--accent-ink`, `--border-subtle`) mapped to semantic utility classes (`bg-canvas`, `bg-surface`, `text-ink`, `text-muted`, `text-accent`, `bg-accent`):
- `minimal` (default, also anchored on `:root` for non-list pages)
- `festive`
- `botanical`
- `midnight`
- `playful`

## App Shell, HTMX Conventions & Error Handling

- **Navigation Header:** Brand link (`<pathPrefix>/`), list switcher & **New List** modal/form (`POST /lists`), **Shopping For** (`/shopping`, hidden for `PENDING` users), **Approve Users** link + `#admin-pending-badge` (for `ADMIN` users, using `hx-get="<pathPrefix>/admin/pending-badge" hx-trigger="focus from:window throttle:500ms, visibilitychange[document.visibilityState=='visible'] from:document throttle:500ms" hx-swap="outerHTML"`), **Settings Gear (`⚙️`)** theme selector (`PATCH /settings/theme`), user display name (with `Pending approval` badge when `PENDING`), and **Log out** (`POST /logout` with `_csrf` token). Unauthenticated pages and signed-out error pages omit authenticated nav controls.
- **HTMX Error & Contention Swapping:** A tiny embedded script listens to `htmx:beforeSwap` so `400`, `403`, `404`, `409`, `422`, and `500` responses allow swapping (`evt.detail.shouldSwap = true; evt.detail.isError = false`), while `401` honors `HX-Redirect`. Toast-only HTMX errors (`400`, `403`, `404`, `500`) return `HX-Reswap: none` + OOB `#toast-container` so the triggering element is not overwritten, whereas `409` claim contention intentionally swaps `outerHTML` on `#available-item-{id}` + OOB `#toast-container` and `422` swaps inline validation errors.
- **Toast Container (`#toast-container`):** Fixed `aria-live="polite"` region updated via HTMX OOB swaps for contention notices (*"Already claimed by someone else"*) and confirmations.
- **Styled Error Pages:** `400`, `403`, `404`, and `500` responses render inside the app shell for full-page requests (and concise error toast/alert for HTMX requests).

## Decisions & Alternatives

| Decision | Chosen | Alternatives Considered | Rationale |
|---|---|---|---|
| **Theme inheritance** | `[data-theme="..."]` CSS custom properties on `#list-container` (`minimal` on `:root`) | Passing `theme` query/context into every HTMX partial | Partials stay theme-agnostic while automatically matching the enclosing list container. |
| **Static asset delivery** | `go:embed` vendored `htmx.min.js` + pre-compiled `app.css` | Runtime Tailwind CDN + unpkg HTMX CDN | Ensures offline reliability and deterministic Firefox E2E execution. |

## Open Questions & Future Decisions

### Resolved
1. ✅ All routes, redirects, cookie paths, static URLs, and HTMX `hx-*` endpoints prefix with `BASE_PATH` when configured.

### Deferred
1. None.

## References

- [High-Level Design](../../high-level-design.md)
