# Authentication, Sessions & Mail Delivery Specifications

## Access Boundary & Health Check

- [x] **AUTH-001**: The system shall serve `GET <pathPrefix>/healthz` (and `GET /healthz` when `BASE_PATH` is non-root) without authentication, returning HTTP `200` with body `ok`.
- [x] **AUTH-002**: If an unauthenticated visitor requests any route outside `/login`, `/signup`, `/healthz`, `/static/*`, and (when `-no-env` is active) `/dev/outbox`, then the system shall redirect browser requests (`302`) to `<pathPrefix>/login` (preserving `?next=` for `/invite/{token}`, `/lists/...`, and `/shopping`) and return HTTP `401` with `HX-Redirect: <pathPrefix>/login` for HTMX (`HX-Request: true`) requests.
- [x] **AUTH-003**: When rendering authenticated responses, the system shall set `Cache-Control: no-store` and `Vary: HX-Request`, and on every authenticated interaction shall refresh the `wl_session` expiry for another 400 days (both in `store.Store` and on the `wl_session` cookie).

## Registration, Login & Sessions

- [x] **AUTH-004**: When submitting `POST /signup`, the system shall validate non-empty `username` and password length of at least 8 characters (returning `422` on invalid input and `409` on duplicate username), hash the password with Argon2id, create the user and a default *"List for {username}"* (`hide_claims: true`), create a `wl_session` cookie (`HttpOnly`, `SameSite=Lax`, 400-day expiry), and redirect (`302`) to the validated `?next=` path or `<pathPrefix>/`.
- [x] **AUTH-005**: When submitting `POST /login`, the system shall verify the Argon2id password hash for `username` (returning `401` on invalid credentials), delete only the incoming `wl_session` cookie's session if present, create a fresh 400-day `wl_session` (`HttpOnly`, `SameSite=Lax`, 400-day server-side & cookie expiry) and per-session CSRF token, and redirect (`302`) to the validated `?next=` path or `<pathPrefix>/`.
- [x] **AUTH-006**: When validating a `?next=` redirect parameter on `/login` or `/signup`, the system shall reject ASCII control characters, `//`, `\`, and URL schemes, strip `pathPrefix` if present, accept only paths matching `/invite/...`, `/lists/...`, or exact `/shopping`, and re-prepend `pathPrefix` on redirect—otherwise falling back to `<pathPrefix>/`.
- [x] **AUTH-007**: When `POST /logout` is submitted by an authenticated user with a valid CSRF token, the system shall delete the `wl_session` from `store.Store`, clear the session cookie, and redirect (`302`) to `<pathPrefix>/login`.
- [x] **AUTH-013**: When an already-authenticated user requests `GET /login` or `GET /signup`, the system shall redirect (`302`) to `<pathPrefix>/`; while unauthenticated, `GET /login` and `GET /signup` shall preserve any safe `?next=` parameter across `/login` ↔ `/signup` navigation links.

## Admin Approval & Notification Badge

- [x] **AUTH-014**: When an `ADMIN` user requests `GET /admin/users` (non-admins receive `403`), the system shall render `#pending-user-{id}` rows (with display name, email, and Approve button) or an empty-state message when 0 pending users exist; when an `ADMIN` submits `POST /admin/users/{id}/approve` (non-admins receive `403`, missing user `404`), the system shall approve the user, remove `#pending-user-{id}` via `outerHTML`, and update `#admin-pending-badge` via `hx-swap-oob="outerHTML:#admin-pending-badge"` using the same `#admin-pending-badge` fragment as `AUTH-015`.
- [x] **AUTH-015**: When an `ADMIN` user requests `GET /admin/pending-badge` (non-admins receive `403`), the system shall return `<span id="admin-pending-badge" ...>` containing the exact integer count of `PENDING` users when `> 0` or completely empty (`<span></span>` with zero whitespace) when `0`, preserving `hx-get`, `hx-trigger="focus from:window throttle:500ms, visibilitychange[document.visibilityState=='visible'] from:document throttle:500ms"`, and `hx-swap="outerHTML"`.

## CSRF Protection

- [x] **AUTH-008**: When processing any authenticated mutating request (`POST`, `PATCH`, `PUT`, `DELETE`) outside `/login`, `/signup`, `/forgot-password`, and `/reset-password`, the system shall validate the per-session CSRF token from the `X-CSRF-Token` header or `_csrf` form field and return HTTP `403` on mismatch or absence.
- [x] **AUTH-009**: When processing any mutating request on `/login`, `/signup`, `/forgot-password`, or `/reset-password` (regardless of whether `wl_session` is present), the system shall validate the `wl_csrf` double-submit cookie (`HttpOnly`, `SameSite=Lax`) against the `_csrf` form field and return HTTP `403` on mismatch or absence.

## Magic-Link, Password Reset & Dev Outbox

- [x] **AUTH-010**: When `POST /forgot-password` is submitted with an `email` and `action` (`"reset"` default if omitted, or `"magic"`), the system shall return a generic `200` confirmation regardless of whether the email exists, and if the user exists shall store a single-use 1-hour `:WL_AuthToken` (`token_hash`) and dispatch the link via `MailSender` (using SMTP when `SMTP_HOST` is configured, or `DevOutbox` otherwise).
- [x] **AUTH-011**: When `GET /reset-password?token=...` receives a valid, unexpired, unused `reset` token it shall render the password-reset form (and return `400` on invalid, expired, used, or wrong-purpose tokens); when `GET /magic-link?token=...` or `POST /reset-password?token=...` succeeds with a valid, unexpired, unused matching-purpose token (and password length `>= 8` on reset, preserving the token on `422` validation failure), the system shall update the user's Argon2id password hash (on reset), atomically mark the token `used_at`, invalidate all prior sessions and outstanding auth tokens for that user (on password reset), create a fresh 400-day `wl_session` (`HttpOnly`, `SameSite=Lax`, 400-day server-side & cookie expiry), and redirect (`302`) to `<pathPrefix>/` (returning `400` if invalid, expired, used, or wrong-purpose).
- [x] **AUTH-012**: Where `-no-env` is active, `GET /dev/outbox` shall return a JSON array of sent `DevOutbox` messages (`to`, `subject`, `action_url`, `sent_at`); otherwise `GET /dev/outbox` shall return HTTP `404`.
