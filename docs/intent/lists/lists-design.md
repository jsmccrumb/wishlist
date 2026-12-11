---
parent: high-level-design
prefix: LIST
---
# Wish Lists, Items & Access Management

## Context and Design Philosophy

List owners maintain personal wish lists (`hide_claims: true`). Item `title` is immutable after creation so existing claimers are never misled; `url` and `notes` are editable inline, `high_priority` is togglable via a star button, and removals are soft-deleted (`owner_deleted_at`). Wish list deletion is out of scope in v1.

## Routes & Ownership

| Route | Method | Role | Behavior |
|---|---|---|---|
| `/` | GET | Auth | Redirects to the user's primary owned list (`/lists/{id}`, ordered by `created_at ASC`), creating a default *"My Wish List"* (`hide_claims: true`) if none exists. |
| `/lists` | POST | Auth | Creates a new `WL_WishList` (`title` non-empty, `hide_claims` defaulting to `true` and immutable after creation) with a 128-bit+ `crypto/rand` URL-safe `invite_token` and `invites_enabled: true`, redirecting to `/lists/{id}`. |
| `/lists/{id}` | GET | Owner or `CAN_VIEW` | Dispatches to Owner View (`lists`) if `(me)-[:WL_OWNS]->(list)` or Shopper View (`claims`) if `(me)-[:WL_CAN_VIEW]->(list)`; returns `404` if list does not exist, `403` if unauthorized. |
| `/lists/{id}/items` | POST | Owner | Adds a `:WL_Item` (`title` non-empty and immutable after creation, optional `url`, optional `notes`, `high_priority` boolean, `position` = max+1) and returns the new owner item card appended to `#owner-items` (or `422` inline error); on `2xx` success the client resets `#add-item-form` and clears `#add-item-error`. |
| `/items/{id}/priority` | PATCH / POST | Owner | Toggles `high_priority` on an active `:WL_Item` (`owner_deleted_at IS NULL`) and returns the updated star toggle button (`★` when `high_priority`, `☆` otherwise). |
| `/items/{id}/url` | GET | Owner | Returns the static rendered link block for `#item-url-{id}` with an `Add Link` button when empty or `Edit Link` button when present (`404` if soft-deleted). |
| `/items/{id}/url/edit` | GET | Owner | Returns the inline URL `<input type="url">` HTMX form for `#item-url-{id}` (`404` if soft-deleted). |
| `/items/{id}/url` | PATCH | Owner | Validates `url` (empty allowed to clear; non-empty must be `http://` or `https://`), updates `item.url` and `item.updated_at` in `store.Store`, and swaps the rendered static link block into `#item-url-{id}` (`422` inline error on invalid URL, `404` if soft-deleted). |
| `/items/{id}/notes` | GET | Owner | Returns the static rendered notes block for `#item-notes-{id}` (used for cancelling inline edit; `404` if soft-deleted). |
| `/items/{id}/notes/edit` | GET | Owner | Returns the inline `<textarea>` HTMX form for `#item-notes-{id}` (`404` if soft-deleted). |
| `/items/{id}/notes` | PATCH | Owner | Updates `item.notes` and `item.updated_at` in `store.Store` and swaps the rendered static notes view into `#item-notes-{id}` (`404` if soft-deleted). |
| `/items/{id}/move` | POST | Owner | Accepts `direction=up|down` (`400` if invalid, `404` if soft-deleted). Swaps `position` with adjacent non-deleted item (no-op at list boundary) and swaps updated `#owner-items` list. |
| `/items/{id}` | DELETE | Owner | Soft-deletes item (`SET i.owner_deleted_at = datetime()`) and returns uniform `200` empty HTML (`hx-swap="outerHTML"`) regardless of claim state (idempotent if already deleted). |
| `/lists/{id}/settings` | PATCH | Owner | Updates `title` and/or `invites_enabled` (`true`/`false`, using explicit form field/hidden input); returns `400` if `hide_claims` is submitted. Updates `#list-container` via HTMX swap. |
| `/lists/{id}/invite/regenerate` | POST | Owner | Generates a new `invite_token` (invalidating the old link without removing existing `WL_CAN_VIEW` edges) and swaps the updated invite URL block (`#invite-link-box`). |
| `/lists/{id}/access/{userId}` | DELETE | Owner | Calls `store.RevokeAccess(ownerID, listID, userID)` atomically (recording `WL_REVOKED {invite_token}` for the current token without rotating `invite_token`) and removes `#viewer-row-{userId}` (`outerHTML` empty). |
| `/invite/{token}` | GET | Auth (or redirects) | If signed out, redirects to `/login?next=/invite/{token}`. If signed in, evaluates in order: (1) `404` if `{token}` matches no list; (2) if `me` owns the list, redirects to `/lists/{id}`; (3) if `me.Status == "PENDING"`, renders `403` *"Your account is pending admin approval"*; (4) if list owner is `PENDING`, renders `403` *"This list cannot be shared while its owner is pending approval"*; (5) if `me` already holds `WL_CAN_VIEW`, redirects to `/lists/{id}`; (6) if `me` has a `WL_REVOKED` block matching `wl.invite_token`, renders `403` *"This link is expired, ask for a new one"*; (7) if `invites_enabled == false`, renders `403` *"Invites are currently disabled"*; (8) otherwise records `WL_CAN_VIEW {granted_at, via_token}` and redirects to `/lists/{id}`. |

- **Provisional (`PENDING`) User Restrictions:** While `user.status == "PENDING"`, the user can manage their own lists and items (`/`, `/lists`, `/lists/{id}` for owned lists, item add/notes/move/delete, title/theme settings), but:
  - **Cannot share:** Owner view hides the copyable invite link, `invites_enabled` control, `Regenerate Invite`, and `Authorized Viewers`, displaying a *"Pending admin approval — sharing is disabled until approved"* notice; `POST /lists/{id}/invite/regenerate`, `DELETE /lists/{id}/access/{userId}`, and `invites_enabled` in `PATCH /lists/{id}/settings` return `403`, and `GET /invite/{token}` for a `PENDING` owner's list returns `403`.
  - **Cannot view other lists:** `GET /invite/{token}`, `GET /lists/{id}` (non-owned, `404` checked first), `GET /shopping`, and all claim endpoints return `403` *"Your account is pending admin approval"* for `PENDING` users.

## Data Validation & Invariants

- **URL Validation:** `item.url` is trimmed; if non-empty, must parse as `http://` or `https://` with a non-empty `Host` (rejecting `javascript:`, `data:`, and control characters with `422`).
- **Theme Allowlist:** `theme` must be one of `minimal`, `festive`, `botanical`, `midnight` (`400` otherwise).
- **Immutability:** No endpoint accepts edits to `item.title` or `list.hide_claims`.
- **Owner Role Blindness:** When `list.hide_claims == true`, `GetOwnerList` projects only list metadata, non-deleted items (`owner_deleted_at IS NULL`) ordered by `position ASC, created_at ASC`, and `WL_CAN_VIEW` viewer audit list—never claim counts, claim statuses, or claimer identities. When `list.hide_claims == false`, the owner projection includes claim summary (`claimer_display_name`, `purchased`) on active items (`owner_deleted_at IS NULL`).

## Decisions & Alternatives

| Decision | Chosen | Alternatives Considered | Rationale |
|---|---|---|---|
| **Item reordering mechanism** | Server-side `up`/`down` move endpoint swapping `position` | Drag-and-drop JS library with JSON reorder payload | Keeps zero client state and works cleanly with HTMX + keyboard/button accessibility. |
| **Owner visiting `/invite/{token}`** | Redirect to owner view without creating `WL_CAN_VIEW` | Granting self `WL_CAN_VIEW` | Prevents an owner from entering the shopper view on their own `hide_claims: true` list. |

## Open Questions & Future Decisions

### Resolved
1. ✅ Existing `WL_CAN_VIEW` viewers visiting `/invite/{token}` when `invites_enabled = false` still reach `/lists/{id}` because they already have access.

### Deferred
1. None.

## References

- [High-Level Design](../../high-level-design.md)
