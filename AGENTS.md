# Wishlist

A private wish list and gift-claiming web application built with Go, HTMX, Tailwind CSS, and Neo4j.

## LID

- Mode: Full
- Version: 1.0.0

### Linked-Intent Development Rules

- Follow the six-phase LID workflow (`HLD → LLD → EARS → intent-narrowing edge audit → tests-first → code`).
- Every behavioral EARS requirement lives in `docs/intent/<segment>/<segment>-specs.md` with a stable ID.
- All tests and implementation entry points carry `// @spec <ID>` annotations tracing back to EARS specs.
- Keep design docs context-free: write docs as if authored fresh today from current intent alone.

## Conventions

- **Go:** Standard library `net/http` and `html/template`; minimal external dependencies (`neo4j/neo4j-go-driver/v5`, `golang.org/x/crypto/argon2`, `godog`, `playwright-go`).
- **E2E Testing:** Pure-Go BDD suite using `godog` and `playwright-go` running in Firefox against an isolated ephemeral server (`-no-env` on a dedicated test port).
