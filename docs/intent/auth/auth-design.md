---
parent: high-level-design
prefix: AUTH
---
# Authentication, Sessions & Mail Delivery

## Context and Design Philosophy

Every application route—including wish lists, shopping dashboards, and `/invite/{token}` links—requires an authenticated session. Signed-out visitors can access only `/login`, `/signup`, `/forgot-password`, `/reset-password`, `/magic-link`, `/healthz`, and `/static/` assets (plus `/dev/outbox` when `-no-env` is active).

## HTTP Routes & Flows

| Route | Method | Auth | Behavior |
|---|---|---|---|
| `/healthz` | GET | Public | Returns `200 OK` (`ok`) for readiness checks. |
| `/signup` | GET / POST | Public | GET renders signup form (preserving safe `?next=` across `/login` ↔ `/signup` links, or redirects to `/` if already signed in). POST validates non-empty `display_name`, valid `email`, password `>= 8` chars (`422` on validation error, `409` on duplicate email); hashes password with Argon2id, creates user + default *"My Wish List"* (`hide_claims: true`), creates fresh `wl_session`, and redirects to safe `next` or `/`. |
| `/login` | GET / POST | Public | GET renders login form (preserving safe `?next=` across `/login` ↔ `/signup` links, or redirects to `/` if already signed in). POST verifies Argon2id password (`401` on invalid credentials), deletes any prior session, creates a fresh `wl_session` + CSRF token, and redirects to safe `next` or `/`. |
| `/logout` | POST | Auth | Validates CSRF (`_csrf` or `X-CSRF-Token`), deletes `wl_session` from `store.Store`, clears cookie, redirects to `/login`. |
| `/forgot-password` | GET / POST | Public | Accepts `email` and `action` (`"reset"` default or `"magic"`). If user exists, creates single-use `:WL_AuthToken` (`purpose: "reset" | "magic"`, 1-hour TTL) and sends link (`/reset-password?token=...` or `/magic-link?token=...`) via `MailSender`. Always returns generic confirmation (`200`) to prevent email enumeration. |
| `/reset-password` | GET / POST | Public | Sets `Cache-Control: no-store` and `Referrer-Policy: no-referrer`. Validates `?token=`; on invalid/expired/used token renders `400` error page. On POST, validates password `>= 8` chars (`422` without consuming token), updates Argon2id hash, consumes token atomically (`used_at`), invalidates all prior sessions and outstanding auth tokens for that user, creates fresh `wl_session`, and redirects to `/`. |
| `/magic-link` | GET | Public | Sets `Cache-Control: no-store` and `Referrer-Policy: no-referrer`. Validates and atomically consumes `purpose: "magic"` `?token=`, creates fresh `wl_session`, and redirects to `/`; renders `400` error page if invalid/expired/used. |
| `/dev/outbox` | GET | `-no-env` only | Returns JSON array `[{"to","subject","action_url","sent_at"}]` of recent `DevOutbox` messages when running with `-no-env`; returns `404` otherwise. |
| `/admin/users` | GET | `ADMIN` | Renders pending users awaiting approval (`403` for non-admin). |
| `/admin/users/{id}/approve` | POST | `ADMIN` | Idempotently sets target user `status` to `APPROVED`, removes `#pending-user-{id}` via HTMX `outerHTML`, and updates `#admin-pending-badge` via `hx-swap-oob="outerHTML:#admin-pending-badge"` preserving the focus-refresh trigger (`403` for non-admin, `404` if missing). |
| `/admin/pending-badge` | GET | `ADMIN` | Returns the `#admin-pending-badge` fragment (`403` for non-admin) showing the count of `PENDING` users when `> 0`, or an empty `#admin-pending-badge` span when `0`, preserving `hx-get`, `hx-trigger`, and `hx-swap="outerHTML"`. |

## Security Controls

- **Argon2id Password Hashing:** `time=1`, `memory=64*1024` KiB, `threads=4`, `keyLen=32`, 16-byte `crypto/rand` salt, encoded in standard PHC format (`$argon2id$v=19$...`) and verified in constant time.
- **Session Cookies (`wl_session`):** Opaque 32-byte `crypto/rand` session ID stored in `store.Store` (`:WL_Session` with **400-day** absolute expiry). Cookie attributes: `HttpOnly: true`, `SameSite: Lax`, `Path: <BASE_PATH>`, `Secure` set by explicit `COOKIE_SECURE` (`true`/`false`) when configured, otherwise `true` when `r.TLS != nil`, `X-Forwarded-Proto: https`, or `BASE_URL` starts with `https://` (`false` for plain-HTTP local/`-no-env` E2E).
- **Unauthenticated HTMX Requests:** When an unauthenticated request carries `HX-Request: true`, return `401` with `HX-Redirect: <pathPrefix>/login` (where `pathPrefix` is `""` when `BASE_PATH == "/"`, else `BASE_PATH`) rather than `302` so login HTML never swaps into a partial container.
- **CSRF Protection (`403` on failure):**
  - **Authenticated requests:** Per-session 32-byte random CSRF token embedded on `<body hx-headers='{"X-CSRF-Token": "..."}'>` and hidden `_csrf` form fields; middleware validates `X-CSRF-Token` or `_csrf` on all `POST`/`PATCH`/`PUT`/`DELETE` requests.
  - **Pre-auth requests (`/login`, `/signup`, `/forgot-password`, `/reset-password`):** Double-submit `wl_csrf` cookie (`HttpOnly: true`, `SameSite: Lax`, `Path: <BASE_PATH>`, same conditional `Secure` rule) matched against hidden `_csrf` form field.
- **Safe `?next=` Redirects:** Reject ASCII control characters (`\r`, `\n`, `\t`), `//`, `\`, and URL schemes. Strip `pathPrefix` if present, require matching `/invite/...`, `/lists/...`, or `/shopping`, and prepend `pathPrefix` on redirect; anything else falls back to `<pathPrefix>/`.
- **Cache-Control:** All authenticated responses set `Cache-Control: no-store` and `Vary: HX-Request`.

## MailSender & DevOutbox

`MailSender` interface (`Send(ctx, to, subject, bodyText, actionURL) error`):
- **SMTP implementation:** Used when `SMTP_HOST` is configured.
- **DevOutbox implementation:** Used when `SMTP_HOST` is unset or `-no-env` is active; stores sent messages in a bounded in-memory slice (`to`, `subject`, `action_url`, `sent_at`) and logs the action URL to stdout. `/dev/outbox` is registered **only** when `-no-env` is true.

## Decisions & Alternatives

| Decision | Chosen | Alternatives Considered | Rationale |
|---|---|---|---|
| **Server-side sessions in `store.Store`** | Opaque `wl_session` IDs in `:WL_Session` (14-day absolute expiry) | Stateless signed JWT cookies | Enables immediate session invalidation on logout and password reset, and keeps token revocation simple. |
| **Pre-auth CSRF** | Double-submit `wl_csrf` cookie + hidden `_csrf` field | Exempting login/signup from CSRF | Prevents login-CSRF and signup-CSRF attacks without requiring a pre-auth server session row. |

## Open Questions & Future Decisions

### Resolved
1. ✅ `/dev/outbox` is strictly gated on `-no-env` so production builds never expose auth tokens.

### Deferred
1. Rate limiting on `/login` and `/forgot-password` (may be handled at reverse proxy or future middleware).

## References

- [High-Level Design](../../high-level-design.md)
