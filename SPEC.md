### 1. System Overview & Access Boundary

* **Authentication Gate:** All application routes—including wish lists, dashboards, and invite links—require an authenticated session. Signed-out visitors see only the **Login** and **Sign-Up** pages.
* **Invite Redemption Flow:** Visiting `/invite/{token}` while signed out redirects to `/login?next=/invite/{token}` (with a link to `/signup?next=/invite/{token}`). Immediately after authentication, the server validates the token, records access in Neo4j, and redirects to the wish list.
* **Role Blindness:** A list owner never sees claim statuses, claim counts, or shopper identities on their own list.

---

### 2. Core Visibility & State Matrix

Items and claims are modeled separately so visibility resolves strictly by the viewer's relationship to the list and item:

| Item State | List Owner (`OWNS`) | Authorized Viewer (`CAN_VIEW`) | Original Claimer (`CLAIMED`) |
| --- | --- | --- | --- |
| **Active & Unclaimed** | Visible | Visible (claimable) | Visible (claimable) |
| **Active & Claimed** | Visible (no claim indicator) | Hidden | Visible (in "Claimed by You") |
| **Owner-Removed & Unclaimed** | Hidden | Hidden | Hidden |
| **Owner-Removed & Claimed** | Hidden | Hidden | Visible (badged *"Removed by owner"*) |

* **Immutable Core Fields, Editable Notes:** Once an item is added, its title, URL, and quantity are immutable (to change those, the owner removes the item and adds a new one). Only the **`notes`** field is editable inline by the owner.
* **Note-Change Detection:** When a shopper claims an item, the claim snapshots `notes_at_claim`. If the owner edits `notes` afterward and `item.notes <> claim.notes_at_claim`, the claimer sees a *"Notes updated since you claimed this"* badge.
* **Unclaiming & Fulfillment Tracking:** Claimers can **Unclaim** an item (releasing it back to the active pool for other viewers) and toggle a private **`purchased`** flag for their own shopping checklist.
* **Multi-Quantity Support:** Items default to `quantity: 1` (with optional multi-quantity support). An item remains visible to other `CAN_VIEW` users until `active_claims == item.quantity`.

---

### 3. Neo4j Graph Data Model

#### Nodes & Properties

* **`(:User)`**: `id` (UUID), `email` (unique), `display_name`, `password_hash`, `created_at`
* **`(:WishList)`**: `id` (UUID), `title`, `theme` (enum string), `invite_token` (random URL-safe string), `invites_enabled` (boolean, default `true`), `created_at`, `updated_at`
* **`(:Item)`**: `id` (UUID), `title`, `url` (optional), `notes` (optional), `quantity` (int, default `1`), `created_at`, `updated_at`, `owner_deleted_at` (nullable datetime)

#### Relationships

* **`(:User)-[:OWNS]->(:WishList)`**: One-to-many ownership (supports personal lists as well as managed/proxy lists for kids, with a `hide_claims` boolean on the list defaulting to `true` for personal lists).
* **`(:User)-[:CAN_VIEW {granted_at, via_token}]->(:WishList)`**: Explicit access control list (ACL) tracking every user granted access via an invite link.
* **`(:WishList)-[:CONTAINS]->(:Item)`**: Links items to their parent wish list.
* **`(:User)-[:CLAIMED {id, claimed_at, purchased, notes_at_claim}]->(:Item)`**: Tracks individual claims and snapshots the item's notes at claim time.

#### Constraints & Concurrency

* **Uniqueness Constraints:** Enforce unique constraints on `User.id`, `User.email`, `WishList.id`, `WishList.invite_token`, and `Item.id`.
* **Atomic Claim Locking:** Because Neo4j does not natively enforce unique constraints on relationship counts, execute claims inside a write transaction that acquires a node lock on the target item first (`MATCH (i:Item {id: $itemId}) SET i._lock = timestamp()`), verifies `i.owner_deleted_at IS NULL` and `count(existing_claims) < i.quantity`, and then creates the `[:CLAIMED]` relationship.

---

### 4. Access Management & List Settings

* **Primary Views:**
* **My Wish List:** Add items, reorder items, inline-edit `notes`, soft-delete items (`SET i.owner_deleted_at = datetime()`), and copy the active invite link.
* **Shopping For (Dashboard):** Lists all `WishList` nodes connected via `(me)-[:CAN_VIEW]->(list)` plus an aggregated **"My Claimed Gifts"** checklist grouped by recipient.


* **Advanced Settings Menu (Secondary / Hidden Drawer or Modal):**
* **Theme Selector:** Pick from curated themes (e.g., *Minimal*, *Festive*, *Botanical*, *Midnight*, *Playful*).
* **Toggle Invites (`invites_enabled`):** Pause or re-enable the invite link. When `false`, existing `CAN_VIEW` users retain access, while new visitors hitting `/invite/{token}` receive an *"Invites are currently disabled"* page.
* **Regenerate Invite Link:** Generates a new `invite_token`, invalidating any previously shared URL without removing existing `CAN_VIEW` relationships.
* **Access Audit & Revocation:** Lists all `(:User)` nodes with a `[:CAN_VIEW]` edge to the list, with a **Revoke** button per person (`DELETE` the `CAN_VIEW` relationship). If a revoked user holds an active unpurchased claim, release that claim automatically (or flag it if already marked purchased).



---

### 5. Go + HTMX + Tailwind Architecture

* **Theming via Tailwind + CSS Variables:** Define semantic Tailwind color tokens (`bg-canvas`, `bg-surface`, `text-ink`, `text-muted`, `accent`) backed by CSS custom properties scoped to `[data-theme="..."]` on the list container. Every HTMX fragment response inherits the list's active theme automatically without passing theme parameters through partial handlers.
* **Out-of-Band (OOB) Claim Swaps:** `POST /items/{id}/claim` removes the item card from the unclaimed list (`hx-swap="outerHTML"`) and appends it via `hx-swap-oob="beforeend:#claimed-drawer"` into the shopper's **"Claimed by You"** section. If a concurrent claim takes the last slot first, return an OOB toast (*"Already claimed by someone else"*) while removing the card.
* **Inline Notes Editing:** `GET /items/{id}/notes/edit` swaps the static notes block for a compact `<textarea>` form; `PATCH /items/{id}/notes` persists the updated `notes` property in Neo4j and swaps back the rendered notes view.
* **Security & Caching:**
* Serve all authenticated list and dashboard routes with `Cache-Control: no-store` so browser Back navigation never exposes stale claim states.
* Attach a global CSRF token on `<body>` via `hx-headers='{"X-CSRF-Token": "..."}'` for all mutating HTMX requests.
* Use Argon2id for password hashing with `HttpOnly`, `Secure`, `SameSite=Lax` session cookies, plus a password-reset or magic-link login flow for infrequent holiday users.



---

Would you like to expand this into a formal `SPEC.md` covering the exact Cypher queries, HTTP route contracts, and HTMX partial specifications?
