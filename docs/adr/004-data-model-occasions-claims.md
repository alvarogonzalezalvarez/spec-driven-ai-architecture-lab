# ADR-004: Data Model for Occasions and Claims, and the Zero-Leakage Invariant

- **Status:** Accepted
- **Date:** 2026-12-19
- **Supersedes:** none

## Context
Claims belong to an occasion: Christmas / Three Kings' Day now, birthdays and name days later. The MVP has a single implicit occasion, but the model must not need a migration when more occasions arrive.

Two rules drive the model:
- **Zero-leakage invariant:** the owner of a list must never learn anything about claims on that list, directly or through side channels.
- **Atomic claiming:** concurrent claimers must not both succeed.

The stack is PostgreSQL 18 with pgx/sqlc, and ConnectRPC/Protobuf for the API ([ADR-002](002-technology-stack.md)). Viewer scope and family membership come from [ADR-003](003-authentication-and-sessions.md).

## Decision Drivers
- The invariant holds by construction at several layers, not by UI discipline.
- Claiming is atomic with no application-level locking.
- Occasions are first-class from day one.
- The invariant is testable as an executable acceptance criterion.

## Alternatives Evaluated
### 1. Claim state as columns on `items` (`claimed_by`, `claimed_at`, `version`)
- **Pros:** simplest queries; optimistic locking on the item row.
- **Cons:**
  - Every claim mutates the owner's item row, which changes `updated_at`, `version` and ETags: a side channel by design.
  - The owner query must actively *exclude* the columns, so a single `SELECT *` leaks.
  - Not per-occasion.

### 2. Separate `claims` table keyed by occasion, plus per-audience read models (chosen)
- **Pros:**
  - Claims never touch `items`.
  - The owner read model never joins `claims`.
  - Atomicity comes from a unique constraint.
  - Per-occasion by construction.
  - Row-level security can hide claims from owners at the database layer.
- **Cons:**
  - More tables and queries, plus RLS configuration and test effort.

### 3. Event-sourced claims
- **Pros:** full audit trail; "reveal after the occasion" becomes easy later.
- **Cons:** unjustified complexity for the MVP; projections reintroduce the same leak risks.

## Decision
Adopt **option 2**.

### Schema (sketch, refined in specs)
- `families`, `users`, `identities`, `memberships` (ADR-003).
- `occasions(id, family_id, kind, name, starts_on, ends_on)`. The MVP seeds one implicit occasion per family; the API does not yet expose occasion selection.
- `wishlists(id, family_id, owner_member_id)`.
- `items(id, wishlist_id, title, url, notes, priority, position, version, created_at, updated_at, archived_at)`. The owner edits items with optimistic locking on `version`.
- `claims(id, occasion_id, item_id, claimant_member_id, created_at)` with `UNIQUE (occasion_id, item_id)`.
- IDs are UUIDv7, generated natively with `uuidv7()` since PostgreSQL 18.

### Concurrency
- **Claim:**
  ```sql
  INSERT INTO claims (...) VALUES (...)
  ON CONFLICT (occasion_id, item_id) DO NOTHING
  RETURNING id
  ```
  Zero rows means "already claimed", a message shown only to non-owners. No optimistic locking is needed; the constraint is the arbiter.
- **Unclaim:** `DELETE FROM claims WHERE item_id = $1 AND occasion_id = $2 AND claimant_member_id = $3`.
- Claims never update `items` rows: no `updated_at` or `version` bump, and no trigger.
- Quantities (e.g. "3 books") are out of scope. If they come, they will be added through a spec using row locking or a serializable transaction.

### Zero-leakage, layer by layer
1. **Audience-specific read models.**
   - Distinct sqlc queries and distinct proto messages: `OwnerWishlistView`/`OwnerItemView` contain no claim-derived field; `ViewerWishlistView` does.
   - The audience is chosen once, from the server-side viewer scope. The owner path never calls claim queries.
2. **Contract guard.**
   - A Buf custom option or lint check fails CI if any owner-audience message, even through nested or shared submessages, references a claim type or field.
   - Owner views are built as fresh messages, never by decoding a richer message: protobuf preserves unknown fields when decoding, which would re-emit them.
3. **Database defense in depth.**
   - **Per-request context:**
     - Every request runs in exactly one transaction that begins with `SELECT set_config('app.member_id', $1, true)`.
     - Because `is_local = true`, the setting dies with the transaction, on commit and on rollback.
   - **Fail closed:**
     - Policies read the member through `app_current_member_id()`, a function that raises an exception when `current_setting('app.member_id', true)` is missing or empty.
     - So a query without context errors instead of returning rows.
   - **Policies on `claims`:**
     - `SELECT`: the claim's item belongs to a wishlist in the current member's family, *and* that wishlist's owner is not the current member.
     - `INSERT … WITH CHECK`: `claimant_member_id = app_current_member_id()`; the item and the occasion belong to the current member's family; the item's wishlist owner is not the current member.
     - `DELETE`: only rows where `claimant_member_id = app_current_member_id()`.
     - No `UPDATE` policy: claims are immutable.
   - The app role is not the table owner, and `FORCE ROW LEVEL SECURITY` is enabled.
   - **Pool hygiene test:** a pgx pooled connection, reused after both a committed and a rolled-back request transaction, never carries the previous `app.member_id`. The next query without context must raise.
4. **Side-channel catalogue.** Each entry becomes an acceptance criterion.
   - **Ordering:** owner views sort only by owner-controlled `position`/`priority`.
   - **Timestamps:** claims never touch item rows. Owner ETags, if any, are computed over the owner view bytes only.
   - **Payload size:** owner views carry no claim-dependent field.
   - **Edit and delete:** never blocked by claims. Deleting is a soft delete (`archived_at`): the owner sees the item gone; the claimant sees "removed by owner".
   - **Counters and aggregates:** per-viewer, always excluding the viewer's own lists (e.g. "12 gifts claimed in the family" must not count the viewer's list).
   - **Notifications:** go to claimants only, never to owners. No "activity in your family" digest includes the recipient's own lists.
   - **Realtime:** per-audience topics. An owner's stream never receives a frame, including "invalidate" pings, caused by claims on their own lists.
   - **Errors:** an owner calling claim RPCs on their own item gets a uniform `PermissionDenied`, decided before any claim lookup. Owner-facing errors never mention claims.
   - **No existence oracle (AC):** given a member of family F, when they claim or unclaim an item that belongs to another family, then the response is identical (code, message, details) to the one for a nonexistent item ID (`NotFound`).
   - **HTTP caching:**
     - Every authenticated response carries `Cache-Control: private, no-store` and `Vary: Cookie`.
     - Connect side-effect-free GET RPCs are never cacheable by Cloudflare.
     - The client clears the TanStack Query cache (and any persisted cache) on logout or account switch; bfcache risk is covered by `no-store`.
   - **Open Graph previews:** unauthenticated crawlers see only generic text.
   - **AI/MCP interfaces:** any AI or MCP feature receives only the viewer-scoped read models through the same application services, with the end user's identity. The model's output is treated as an untrusted channel that may echo anything in its context.
5. **Executable invariant (metamorphic test).** Given an owner's list and any sequence of claim/unclaim operations by other members, every owner-facing RPC returns identical status, body bytes and headers (excluding `Date` and trace IDs) before and after the sequence. The owner's realtime stream receives zero frames during it. A property-based variant generates random sequences.

### Out of scope
These are known limits, documented here rather than mitigated:
- An owner using a second invited account to peek.
- A shared device or account within a household.
- Database administrators.
- Lists shared across several families, and "reveal after the occasion". Each needs its own spec and possibly an ADR.

## Consequences
- **Positive:**
  - The invariant is enforced by schema, contract and database policy, and verified by an executable test.
  - Claiming is correct under concurrency with a single SQL statement.
  - Multiple occasions need no migration.
- **Negative / trade-offs:**
  - Duplicate read models per audience.
  - RLS adds per-transaction setup and test complexity.
  - Soft deletes need cleanup rules.
- **Follow-ups:**
  - The first feature specs turn the side-channel catalogue into AC IDs referenced by tests.
  - The contract-guard implementation (Buf plugin vs lint test) is decided in the walking-skeleton spec.
  - Decide whether lists can be shared across families before multi-family support.
  - Add `occasions.honoree_member_id` (nullable) for birthdays and name days. The honoree's own lists are then the owner-protected ones for that occasion.

## References
All accessed 2026-12-19.
- PostgreSQL `INSERT … ON CONFLICT`: https://www.postgresql.org/docs/18/sql-insert.html
- PostgreSQL row security policies: https://www.postgresql.org/docs/18/ddl-rowsecurity.html
- PostgreSQL 18 UUID functions (`uuidv7()`): https://www.postgresql.org/docs/18/functions-uuid.html
- Protobuf language guide (proto3), section "Unknown Fields": https://protobuf.dev/programming-guides/proto3/
- Connect protocol (GET for side-effect-free RPCs): https://connectrpc.com/docs/protocol/
