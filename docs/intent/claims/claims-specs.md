# Gift Claiming, Visibility & Shopping Dashboard Specifications

## Visibility Matrix

- [x] **CLAIM-001**: While rendering the Shopper View (`/lists/{id}`) for a `WL_CAN_VIEW` viewer, the system shall always render `#available-items` and `#claimed-drawer` containers (with empty-state placeholders when empty) and populate `#available-items` with only active items (`owner_deleted_at IS NULL`) having `active_claims == 0` (ordered by `position ASC, created_at ASC`, displaying a `★` indicator when `high_priority` is true), hiding all claimed items and all owner-removed unclaimed items.
- [x] **CLAIM-002**: While rendering `#claimed-drawer` (**"Gifts I've Claimed"**) on `/lists/{id}` or **"Gifts I've Claimed"** on `/shopping` for a shopper, the system shall display all items claimed by that user (`in_cart`, `bought`, `wrapped`), showing a *"Removed by owner"* badge when `item.owner_deleted_at` is non-null and a *"Notes updated since you added this"* badge when `coalesce(item.notes, "") != claim.notes_at_claim`.

## Atomic Claiming & HTMX OOB Swaps

- [x] **CLAIM-003**: When a `WL_CAN_VIEW` shopper submits `POST /items/{id}/claim` (**Claim this gift**, targeting `#available-item-{id}`), the system shall atomically create a `WL_CLAIMED` edge with `status: "in_cart"` and `notes_at_claim`, return updated `#available-items` OOB, append the claimed card via `hx-swap-oob="beforeend:#claimed-drawer"`, and delete `#claimed-empty` via OOB.
- [x] **CLAIM-004**: If `POST /items/{id}/claim` fails due to claim contention (`ErrAlreadyClaimed`) or owner removal (`ErrItemRemoved`), then the system shall return HTTP `409` with empty `outerHTML` to remove `#available-item-{id}` and an OOB `#toast-container` message (*"Already claimed by someone else"* or *"Item was removed by owner"*).
- [x] **CLAIM-005**: If `POST /items/{id}/claim` is submitted by a list owner or a user without `WL_CAN_VIEW` (`ErrForbidden`), then the system shall return HTTP `403` with `HX-Reswap: none` and an OOB `#toast-container` error (*"Access revoked"* or *"Forbidden"*).

## Cart Removal & 3-State Fulfillment Tracking

- [x] **CLAIM-006**: When a user submits `POST /claims/{claimId}/unclaim` (or `DELETE /claims/{claimId}/unclaim`), the system shall return `404` if `claimId` does not exist, `403` if owned by another user, and otherwise delete the `WL_CLAIMED` edge (regardless of `in_cart`/`bought`/`wrapped` status) and return empty `outerHTML` to remove the cart card.
- [x] **CLAIM-007**: When `POST /claims/{claimId}/unclaim` is invoked from `/lists/{id}` (`view=list`, default if omitted), the system shall restore `#claimed-empty` via OOB whenever `#claimed-drawer` becomes empty (regardless of `owner_deleted_at`), and if `owner_deleted_at IS NULL` while the user still holds `WL_CAN_VIEW` shall also restore the sorted `#available-items` container via `hx-swap-oob="outerHTML:#available-items"` (leaving `#available-items` unchanged when `owner_deleted_at` is non-null).
- [x] **CLAIM-008**: When a user submits `PATCH /claims/{claimId}/status` (or `POST /claims/{claimId}/status`, or `/claims/{claimId}/purchased`) with `status` in `{in_cart, bought, wrapped}` (`400` on invalid status), the system shall return `404` if `claimId` does not exist, `403` if owned by another user, and otherwise update `status` on their `WL_CLAIMED` edge—even if `WL_CAN_VIEW` was later revoked—and return the updated card matching `view=list` (default) or `view=shopping`, preserving *"Access revoked"* and *"Removed by owner"* badges.

## Shopping For Dashboard

- [x] **CLAIM-009**: When an authenticated user requests `GET /shopping`, the system shall display: (1) an **"All shared lists"** section showing each shared list (`<strong>{list_title}</strong> ({owner_username})`) with its available items directly underneath and collapsible per-person sections whose collapsed state persists in `localStorage` across page refreshes; (2) a **"Gifts I have claimed"** checklist grouped by recipient; and (3) a **"My Lists"** section displaying the user's own lists and items for reference.
- [x] **CLAIM-010**: While rendering **"Gifts I've Claimed"** on `GET /shopping`, if a shopper holds a retained `bought` or `wrapped` item on a list where they no longer hold `WL_CAN_VIEW` (even if later toggled back to `in_cart`), the system shall display an *"Access revoked"* badge on that item (coexisting with *"Removed by owner"* if applicable).
- [x] **CLAIM-011**: If a user with `status == "PENDING"` requests `GET /shopping` or any claim endpoint (`POST /items/{id}/claim`, `/claims/{claimId}/unclaim`, `/claims/{claimId}/status`, `/claims/{claimId}/purchased`), then the system shall immediately return HTTP `403` (*"Your account is pending admin approval"*) before resource lookup.
