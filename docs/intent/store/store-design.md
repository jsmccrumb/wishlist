---
parent: high-level-design
prefix: STORE
---
# Store & Persistence Layer

## Context and Design Philosophy

Wishlist separates domain handlers from persistence behind a single `store.Store` interface implemented by `Neo4jStore` (primary persistent database) and `GraphStore` (mutex-serialized in-memory fallback for `-no-env` and local development). Both stores must uphold identical graph semantics, uniqueness guarantees, and atomic claim-locking behavior so tests run against `GraphStore` faithfully predict `Neo4jStore` behavior in production.

## Store Selection & Startup Semantics

- **Neo4j Configured (`NEO4J_URI`, `NEO4J_USER`, `NEO4J_PASSWORD` all set, and `-no-env` not passed):** Connect to Neo4j via `neo4j-go-driver/v5`, verify connectivity with `VerifyConnectivity`, and idempotently apply `wl_` uniqueness constraints and indexes before serving HTTP traffic. If Neo4j is unreachable or schema setup fails, fail fast on startup.
- **Partial Configuration:** If one or two of `NEO4J_URI`, `NEO4J_USER`, `NEO4J_PASSWORD` are set without all three (and `-no-env` is not passed), fail fast on startup with an explicit configuration error.
- **Unconfigured / `-no-env` Fallback:** When `-no-env` is passed or all three `NEO4J_*` variables are unset, initialize `GraphStore` and log a startup warning that persistence is ephemeral.

## Neo4j Schema & Namespace Isolation

All labels, relationship types, and constraint/index names use `WL_` / `wl_` prefixes to isolate Wishlist data on shared Neo4j instances:

- **Uniqueness Constraints:**
  - `wl_user_id` (`:WL_User.id`)
  - `wl_user_email` (`:WL_User.email`, stored lowercased/trimmed)
  - `wl_wishlist_id` (`:WL_WishList.id`)
  - `wl_wishlist_token` (`:WL_WishList.invite_token`)
  - `wl_item_id` (`:WL_Item.id`)
  - `wl_session_id` (`:WL_Session.id`)
  - `wl_authtoken_hash` (`:WL_AuthToken.token_hash`)
  - `wl_bootstrap_id` (`:WL_Bootstrap.id`, seeded with `MERGE (:WL_Bootstrap {id: "singleton"})` during schema setup)
- **Indexes:**
  - `wl_claimed_id`: range index on `[:WL_CLAIMED]` property `id` for `/claims/{claimId}/*` lookups.
- **Node & Relationship Details:**
  - `:WL_Session`: `id` (raw 32-byte random ID), `user_id`, `csrf_token`, `expires_at`, `created_at`, linked via `(:WL_Session)-[:WL_FOR_USER]->(:WL_User)`.
  - `:WL_AuthToken`: `token_hash` (SHA-256 of raw token), `user_id`, `purpose` (`"reset"` | `"magic"`), `expires_at`, `used_at` (nullable datetime), linked via `(:WL_AuthToken)-[:WL_FOR_USER]->(:WL_User)`.
  - `(:WL_User)-[:WL_CAN_VIEW {granted_at, via_token}]->(:WL_WishList)`: created via `MERGE` so concurrent `/invite/{token}` redemptions never create duplicate edges. `WL_OWNS` and `WL_CAN_VIEW` never coexist for the same `(user, list)` pair.

- **`:WL_User` Role & Status Bootstrap:** `CreateUser` locks `:WL_Bootstrap {id: "singleton"}` (`SET b._lock = timestamp()` + `WITH b` barrier in Neo4j; `sync.RWMutex` in `GraphStore`) *before* counting `:WL_User` nodes, assigning `role: "ADMIN"` and `status: "APPROVED"` when `0` users exist, and `role: "USER"`, `status: "PENDING"` for all subsequent signups. All `User`-returning store methods (`CreateUser`, `GetUserByEmail`, `GetUserByID`, `GetSession`, `ValidateAuthToken`, `ConsumeAuthToken`) project `Role` and `Status`. `ApproveUser(adminID, targetUserID)` verifies `admin.Role == "ADMIN"` (`ErrForbidden` otherwise) and target existence (`ErrNotFound` otherwise), idempotently setting `target.Status = "APPROVED"`. `ListPendingUsers(adminID)` verifies `admin.Role == "ADMIN"` and returns `PENDING` users ordered by `created_at ASC`. `CountPendingUsers()` returns the count of `PENDING` users.

## Atomic Locking & Concurrency Parity

Because Neo4j runs at `READ_COMMITTED` and does not enforce relationship-count uniqueness constraints natively, write transactions acquire explicit node locks **before** reading mutable state, following a strict lock order (`WL_User -> WL_WishList -> WL_Item`) to prevent deadlocks:

- **`ClaimItem(userID, itemID)`:**
  1. Match `(u:WL_User {id: $userId})` and `(i:WL_Item {id: $itemId})<-[:WL_CONTAINS]-(w:WL_WishList)`.
  2. Acquire write locks in order **before** reading state: `SET u._lock = timestamp()` then `SET i._lock = timestamp()`.
  3. Verify `NOT (u)-[:WL_OWNS]->(w)` unconditionally (owners never claim on their own lists, regardless of `hide_claims`) and verify `(u)-[:WL_CAN_VIEW]->(w)` exists (otherwise return `ErrForbidden`).
  4. Verify `i.owner_deleted_at IS NULL` (otherwise return `ErrItemRemoved`).
  5. Count active `[:WL_CLAIMED]` relationships on `i`; if `active_claims >= i.quantity`, return `ErrAlreadyClaimed`.
  6. Create `(u)-[:WL_CLAIMED {id: $claimId, claimed_at: datetime(), status: "in_cart", notes_at_claim: coalesce(i.notes, "")}]->(i)`.
- **`RevokeAccess(ownerID, listID, targetUserID)`:**
  1. Match `(owner:WL_User {id: $ownerId})-[:WL_OWNS]->(w:WL_WishList {id: $listId})` and `(target:WL_User {id: $targetId})`.
  2. Acquire `SET target._lock = timestamp()` first (matching `ClaimItem`'s user-first lock order).
  3. Delete `(target)-[cv:WL_CAN_VIEW]->(w)` and record `(target)-[:WL_REVOKED {invite_token: w.invite_token, revoked_at: datetime()}]->(w)` so the revoked user cannot redeem `w.invite_token` again until the owner regenerates a new token.
  4. For any `(target)-[c:WL_CLAIMED]->(i)` where `(w)-[:WL_CONTAINS]->(i)`:
     - If `coalesce(c.status, "in_cart") == "in_cart"`, delete `c` (releasing the slot back to the active pool).
     - If `c.status` is `"bought"` or `"wrapped"`, retain `c` so remaining shoppers cannot duplicate-buy an already-bought gift.
- **`AddItem` / `MoveItem`:** Acquire `SET w._lock = timestamp()` on `:WL_WishList` before computing `max(position) + 1` or swapping item `position` values.

`GraphStore` wraps all state-mutating operations in a `sync.RWMutex` write lock and executes the exact same precondition checks atomically.

## Domain Errors

`store.Store` exposes sentinel errors mapped cleanly by HTTP handlers:
- `ErrNotFound`, `ErrForbidden`, `ErrEmailExists`, `ErrAlreadyClaimed`, `ErrItemRemoved`, `ErrTokenInvalid`, `ErrTokenExpiredOrUsed`.

## Contract & Concurrency Test Suite

A shared `RunStoreContractTests(t *testing.T, newStore func() store.Store)` suite verifies both `GraphStore` (always in `go test`) and `Neo4jStore` (when `NEO4J_TEST_URI` is configured):
- Uniqueness constraint enforcement (`email`, `invite_token`).
- Role-blind owner projection (`hide_claims: true` never populates claim fields).
- Parallel goroutine contention on `quantity = 1` and `quantity = 3` items ensuring `active_claims` never exceeds `quantity`.
- Concurrent `ClaimItem` vs `SoftDeleteItem` and `ClaimItem` vs `RevokeAccess`.

## Decisions & Alternatives

| Decision | Chosen | Alternatives Considered | Rationale |
|---|---|---|---|
| **Node lock property (`_lock`) & order** | Lock `WL_User -> WL_Item` (and `WL_WishList` for ordering) via `SET node._lock = timestamp()` before reads | Optimistic retry loop without node lock; locking only `:WL_Item` | Prevents `READ_COMMITTED` interleaving between `ClaimItem` and `RevokeAccess`/`SoftDeleteItem` without deadlocks. |
| **Email canonicalization** | Trim whitespace and lowercase `email` before storage and lookup | Case-sensitive email matching | Prevents duplicate accounts differing only in letter case and avoids login/reset mismatches. |

## Open Questions & Future Decisions

### Resolved
1. ✅ Store selection uses `-no-env` / unset `NEO4J_*` for `GraphStore` and fails fast on partial or unreachable Neo4j configuration.

### Deferred
1. None.

## References

- [High-Level Design](../../high-level-design.md)
