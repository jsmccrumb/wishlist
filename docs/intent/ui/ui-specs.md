# UI Shell, Theming & Server Configuration Specifications

## Configuration & Static Assets

- [x] **UI-001**: The system shall normalize `BASE_PATH` (default `/`; empty string normalizes to `/`, leading `/` enforced, trailing `/` stripped except `/`), listen on `LISTEN_ADDR` (default `:8080`), skip `.env` loading when `-no-env` is passed, resolve external invite/email URLs from `BASE_URL` (falling back to request scheme + `Host`), and prefix all routes, redirects, cookie paths, static URLs, and HTMX endpoint attributes with `pathPrefix` (`""` when `BASE_PATH == "/"`, else `BASE_PATH`).
- [x] **UI-002**: The system shall embed `htmx.min.js` and pre-compiled `app.css` via `go:embed` and serve them from `<pathPrefix>/static/` with zero runtime external CDN requests.
- [x] **UI-003**: When setting `wl_session` or `wl_csrf` cookies, the system shall set `Secure` from explicit `COOKIE_SECURE` (`true`/`false`) when configured, otherwise `true` when `r.TLS != nil`, `X-Forwarded-Proto: https`, or `BASE_URL` starts with `https://`, and `false` otherwise.

## Theming & App Shell

- [x] **UI-004**: The system shall define CSS custom properties (`--bg-canvas`, `--bg-surface`, `--text-ink`, `--text-muted`, `--accent`, `--accent-ink`, `--border-subtle`) scoped to `[data-theme="..."]` for `minimal`, `festive`, `botanical`, `midnight`, and `playful` (with `minimal` anchored on `:root`), apply `data-theme` from the authenticated user's `Theme` (or `minimal` when signed out) on `<html>` and `<body>` across all pages, and allow updating the user's theme via `PATCH /settings/theme` (`theme` form field; `400` on invalid theme; `200` returning updated `#settings-popover` while client updates `<html>`/`<body>` `data-theme`) from the header settings gear (`⚙️`).
- [x] **UI-005**: The system shall render a consistent app shell containing a navigation header with two primary navigation links (**My Lists** and **Shopping** for `APPROVED` users), Approve Users link + pre-populated focus-refreshing `#admin-pending-badge` for `ADMIN` users, Settings Gear (`⚙️`) theme picker, username with `Pending approval` badge when `PENDING`, and CSRF-protected Logout form, plus a `#toast-container` (`aria-live="polite"`) region for authenticated pages, and omit authenticated nav controls on signed-out pages and signed-out error pages.
- [x] **UI-006**: When rendering full-page `400`, `403`, `404`, or `500` responses, the system shall render styled HTML error pages inside the app shell.

## HTMX Error & Swap Handling

- [x] **UI-007**: The system shall configure `htmx:beforeSwap` in client script so `400`, `403`, `404`, `409`, `422`, and `500` HTMX responses allow swapping (`shouldSwap = true`, `isError = false`), while `401` responses honor `HX-Redirect`.
- [x] **UI-008**: When returning a toast-only HTMX error (`400`, `403`, `404`, `500`), the system shall set `HX-Reswap: none` and return an OOB `#toast-container` alert so the triggering element is not overwritten; `422` validation errors shall swap inline into the form's error target.
