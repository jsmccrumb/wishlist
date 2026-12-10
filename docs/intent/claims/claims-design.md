---
parent: high-level-design
prefix: CLAIM
---
# Gift Claiming, Visibility & Shopping Dashboard

## Context and Design Philosophy

Shoppers (`WL_CAN_VIEW`) interact with wish lists through a strict visibility matrix that prevents duplicate gift purchases while insulating personal list owners from claim activity and protecting shoppers from silent owner edits or deletions.

## Visibility Matrix Projection

For a shopper `me` viewing a list `w` (`(me)-[:WL_CAN_VIEW]->(w)`):
- **Active & Available (`owner_deleted_at IS NULL` and `active_claims < quantity`):**
  - Shown in `#available-items` (ordered by `position ASC, created_at ASC`, showing remaining slots `quantity - active_claims` when `quantity > 1`) with an **Add to Cart** button (`POST /items/{id}/claim`).
- **Active & Fully Claimed by Others (`active_claims >= quantity`, `me` has no claim):**
  - **Hidden** from `me`.
- **Owner-Removed & Unclaimed (`owner_deleted_at IS NOT NULL`, no claim by `me`):**
  - **Hidden** from `me`.
- **In Cart by `me` (either `owner_deleted_at IS NULL` or `owner_deleted_at IS NOT NULL`):**
  - Shown in **"In Your Cart"** (`#claimed-drawer`):
    - If `item.owner_deleted_at IS NOT NULL`: displays *"Removed by owner"* badge.
    - If `coalesce(item.notes, "") != claim.notes_at_claim`: displays *"Notes updated since you added this"* badge.
    - Shows 3-state fulfillment controls (**`in_cart`**, **`bought`**, **`wrapped`**) and **Remove from Cart** button.
- Both `#available-items` and `#claimed-drawer` always render in the Shopper List View DOM (with empty-state placeholders when empty) so OOB swaps always have valid targets.

## HTTP Routes & HTMX OOB Swaps

| Route | Method | Role | Behavior |
|---|---|---|---|
| `/shopping` | GET | Auth | Renders **Shopping For** dashboard: all `WL_WishList`s where `(me)-[:WL_CAN_VIEW]->(w)` (ordered by owner display name, list title, with available item count where `owner_deleted_at IS NULL` and `active_claims < quantity`) plus **"My Cart"** checklist grouped by recipient (`owner_display_name`), showing **`in_cart` / `bought` / `wrapped`** status controls, *"Notes updated since you added this"*, *"Removed by owner"*, and *"Access revoked"* badges (which may coexist). |
| `/items/{id}/claim` | POST | `WL_CAN_VIEW` | **Add to Cart** button targets `#available-item-{id}` (`hx-swap="outerHTML"`). Executes atomic `ClaimItem(userID, itemID)`. On `200` success: returns empty `outerHTML` (or updated `#available-items` OOB so remaining counts and empty state stay exact), PLUS `hx-swap-oob="beforeend:#claimed-drawer"` to append the cart card and `<div id="claimed-empty" hx-swap-oob="delete"></div>`. On `409` contention (`ErrAlreadyClaimed` / `ErrItemRemoved`): returns empty `outerHTML` to remove only `#available-item-{id}` + OOB `#toast-container` (*"Already in someone else's cart"* or *"Item was removed by owner"*). Returns `403` with `HX-Reswap: none` + OOB `#toast-container` (*"Access revoked"* or *"Forbidden"*) if unauthorized/owner. |
| `/claims/{claimId}/unclaim` | POST / DELETE | Claimer | **Remove from Cart:** Verifies `(me)-[c:WL_CLAIMED {id: $claimId}]->(i)` and deletes `c` (works for `in_cart`, `bought`, and `wrapped`). Removes the card (`outerHTML` empty). When `view=list` (on `/lists/{id}`), if `i.owner_deleted_at IS NULL` and `me` still has `WL_CAN_VIEW`, swaps `#available-items` via OOB (`hx-swap-oob="outerHTML:#available-items"`) so sorted order and multi-quantity counts stay exact without duplicates (and restores `#claimed-empty` via OOB if `#claimed-drawer` is now empty); if `i.owner_deleted_at IS NOT NULL`, `#available-items` is unchanged. When `view=shopping` (on `/shopping`), returns only the empty `outerHTML` removal. |
| `/claims/{claimId}/status` (alias `/claims/{claimId}/purchased`) | PATCH / POST | Claimer | Sets `c.status` (`in_cart` | `bought` | `wrapped`) for `(me)-[c:WL_CLAIMED {id: $claimId}]->(i)` and returns the updated cart item card fragment matching `view=list` vs `view=shopping` (preserving *"Access revoked"* / *"Removed by owner"* badges). Works even if `WL_CAN_VIEW` was later revoked; setting `status=in_cart` keeps a revoked item retained until explicitly removed from cart. |

## Decisions & Alternatives

| Decision | Chosen | Alternatives Considered | Rationale |
|---|---|---|---|
| **Address unclaim/purchased by `claimId`** | `POST /claims/{claimId}/unclaim` and `PATCH /claims/{claimId}/purchased` | Addressing by `itemId` | Supports multi-quantity items where a single shopper claims more than one unit cleanly. |
| **OOB `#available-items` container swap on unclaim** | Re-render sorted `#available-items` via `hx-swap-oob="outerHTML:#available-items"` on `/lists/{id}` | `beforeend:#available-items` | Prevents duplicate cards when `quantity > 1` and preserves `position ASC, created_at ASC` ordering. |

## Open Questions & Future Decisions

### Resolved
1. ✅ When a claimer unclaims an item whose `owner_deleted_at` is non-null, it is not restored to `#available-items` and becomes hidden everywhere.

### Deferred
1. None.

## References

- [High-Level Design](../../high-level-design.md)
