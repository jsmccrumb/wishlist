---
parent: high-level-design
prefix: E2E
---
# End-to-End Browser Verification (Godog + Playwright Firefox)

## Context and Design Philosophy

A pure-Go BDD suite using `godog` (Gherkin `.feature` files) and `playwright-go` exercises the full Wishlist user lifecycle in a real **Firefox** browser against an isolated ephemeral server compiled once and launched with `-no-env` on a dedicated test port (`8043` or `E2E_PORT`).

## Test Harness Architecture

- **Ephemeral Server Lifecycle:** Before the `godog` suite starts, the harness builds the `./cmd/wishlist` binary into a temporary path, launches it with `-no-env` and `LISTEN_ADDR=:<E2E_PORT>`, polls `GET /healthz` until `200 OK`, and sends SIGTERM/kills the process directly on suite exit (avoiding `go run` orphan child processes).
- **Per-Scenario Isolation:** Each Gherkin scenario uses isolated Firefox `BrowserContext`s per actor (e.g. Admin, Alice, Bob, Carol) so cookies and sessions never collide, with unique generated user emails. Because the suite runs against one shared `-no-env` server, the very first user signed up in the suite is bootstrapped as `ADMIN` (verified in Scenario 1 alongside provisional `PENDING` restrictions, `/admin/users` approval, and `#admin-pending-badge` refresh via `window.dispatchEvent(new Event('focus'))` since headless Firefox context switches do not emit native `window` focus events). Subsequent scenarios use that suite `Admin` to approve newly signed-up actors before testing sharing/claiming flows.
- **Browser Configuration:** Uses `playwright-go` launching **Firefox** (`pw.Firefox.Launch`) headless by default (`E2E_HEADLESS=false` for local debugging).
- **Mail Inspection:** Magic-link and password-reset scenarios query `GET /dev/outbox` (JSON array) to retrieve the generated `action_url` and visit it in Firefox.

## Covered E2E Scenarios

1. **Auth & Invite Redemption:** Signed-out visitor hits `/invite/{token}` -> redirected to `/login?next=/invite/{token}` -> clicks Sign Up preserving `?next=` -> signs up -> lands directly on the invited wish list.
2. **Role Blindness & Claiming OOB Swap:** Owner Alice adds items; Shopper Bob claims an item (moves to `#claimed-drawer` via HTMX OOB); Alice refreshes her list and sees zero claim indicators; Shopper Carol does not see Bob's claimed item.
3. **Concurrent Claim Contention:** Bob and Carol both load Alice's list; Bob claims an item first; Carol clicks Claim on the stale card and sees the *"Already claimed by someone else"* toast while the card disappears.
4. **Notes Update & Owner Removal:** Alice edits `notes` inline -> Bob sees *"Notes updated since you claimed this"* badge. Alice soft-deletes an item -> Bob sees *"Removed by owner"* badge; Bob unclaims it -> item disappears everywhere.
5. **Multi-Quantity & Purchased Checklist:** Item with `quantity: 2` stays visible to Carol (showing 1 remaining) after Bob claims 1 unit, then disappears after Carol claims the 2nd; Bob toggles `purchased` on `/shopping`.
6. **Settings, Theme, Proxy List & Revocation:** Alice switches theme (`festive` reflected on `[data-theme]`), toggles `invites_enabled` off (new visitor sees *"Invites are currently disabled"*), regenerates token, revokes Bob (releasing Bob's unpurchased claim, while retaining Bob's `purchased` claim with *"Access revoked"* on `/shopping`), and creates a managed/proxy list (`hide_claims: false`) where claim status is visible to Alice.
7. **Password Reset & Magic Link:** User requests password reset and magic link via `/forgot-password`, retrieves links from `/dev/outbox`, logs in via `/magic-link`, and resets password via `/reset-password`.

## Decisions & Alternatives

| Decision | Chosen | Alternatives Considered | Rationale |
|---|---|---|---|
| **Browser & BDD Stack** | Pure-Go `godog` + `playwright-go` in Firefox | Node.js Playwright; `httptest`-only checks | Keeps the repo in a single Go toolchain while verifying real Firefox cookies, HTMX OOB swaps, and `[data-theme]` rendering. |
| **Compiled binary over `go run`** | Build binary once and exec directly | `go run ./cmd/wishlist -no-env` | Ensures clean process termination on suite exit without leaving an orphaned child holding `E2E_PORT`. |

## Open Questions & Future Decisions

### Resolved
1. ✅ Firefox is the primary E2E browser (`pw.Firefox.Launch(...)`), matching project requirements.

### Deferred
1. None.

## References

- [High-Level Design](../../high-level-design.md)
