# Spec 02: Authentication, Invitations and Sessions

- **Status:** Approved
- **Capability:** `auth`
- **Amends:** 01 (configuration, HTTP surface, development Compose stack)
- **Related ADRs:** [ADR-003](../docs/adr/003-authentication-and-sessions.md) (authentication and sessions), [ADR-004](../docs/adr/004-data-model-occasions-claims.md) (zero-leakage), [ADR-002](../docs/adr/002-technology-stack.md) (stack and version policy)

## 1. Objective
Relatives sign in with Google or with an emailed code, join a family through a single-use invitation and keep a revocable server-side session.

ADR-003 holds the design and its reasons; this spec does not repeat them. It adds the contracts, settles what ADR-003 left open and turns the "Spike", "Design" and "Added" rows of the [ASVS review](../docs/security/asvs-auth-review.md) into acceptance criteria ([section 9](#9-asvs-traceability)). The code on `spike/auth` is evidence only: it is never merged and its tests do not count here.

## 2. Interface Contracts

### HTTP surface
| Route | Behavior |
|---|---|
| `GET /invite/{token}` | Serves the SPA's `index.html`. No server-side state changes. For a valid token it sets `__Host-invite`; for any other token the body and status are the same and no cookie is set. `Referrer-Policy: strict-origin` |
| `GET /auth/google/callback` | Finishes a Google flow, deletes `__Host-oidc` and answers `303` as section 3 ("How an outcome reaches the SPA") says |
| `/giftlist.*` | Connect RPCs. Everything else that changes state goes here |

- `index.html` carries generic Open Graph tags with no family data.
- The invite page, the callback and Connect responses are `Cache-Control: private, no-store`. Connect responses keep `Vary: Cookie` (spec 01).
- Every HTML page except the invite page sets `Referrer-Policy: same-origin`. All HTML sets `Content-Security-Policy: default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'`.

### Request guard
Applied in this order:
1. **Cross-origin protection:** `http.CrossOriginProtection` for every method other than `GET`, `HEAD` and `OPTIONS`. In addition, such a request (not `GET`, `HEAD` or `OPTIONS`) with neither `Origin` nor `Sec-Fetch-Site` gets `403`, except `HealthService.Check`.
2. **Access:** every RPC declares `(giftlist.options.v1.access)`, a new method option. An interceptor enforces it and denies a method with no value.

| Access | Requires |
|---|---|
| `PUBLIC` | nothing |
| `SESSION` | a valid session of an enabled user |
| `FRESH` | `SESSION`, and an email code verified by this session in the last 10 minutes |
| `ADMIN` | `FRESH`, and the role `admin` in the session's active family |

3. **Viewer scope:** `(user_id, member_id, family_id)` comes from the session row only.

`HealthService.Check` is annotated `PUBLIC`. It keeps reporting the database status (decision 6).

### RPCs
In the two services below, messages of `SESSION`, `FRESH` and `ADMIN` methods are annotated `audience = AUDIENCE_OWNER`, so the contract guard can forbid claim data in them; messages of `PUBLIC` methods are `AUDIENCE_PUBLIC`. Later services choose their own audience (ADR-004).

`giftlist.auth.v1.AuthService`:

| RPC | Access | Purpose |
|---|---|---|
| `GetSignInOptions` | PUBLIC | Whether Google is configured; whether the browser is an embedded webview (and then the "open in browser" links, section 3); the name Google gave, only while the pending step is `JOIN`; whether an invitation is pending, and its family name only with a session or a verified proof; the address of a pending sign-in or link code; the pending step (`JOIN` or `CONFIRM_LINK`), if any |
| `StartGoogleLogin` | PUBLIC | Sets `__Host-oidc`, returns the authorization URL, which always asks Google for its account chooser (`prompt=select_account`) |
| `StartEmailCode` | PUBLIC | Sign-in code, or the code that confirms a link at sign-in (sent to the address of the pending proof, not to one in the request). Sets `__Host-otp` |
| `VerifyEmailCode` | PUBLIC | Returns an `Outcome` (section 3, "Outcome of a proof") |
| `AcceptInvitation`, `RejectInvitation` | PUBLIC | Accepting needs `__Host-invite` and either a session or a `__Host-pending` proof, and takes the display name the person types (trimmed, 1–80 characters, no control characters). It returns an `Outcome`: `SIGNED_IN` when they joined |
| `CancelPendingStep` | PUBLIC | "Use another account": deletes `__Host-pending` and `__Host-otp` and keeps the invitation |
| `GetViewer` | SESSION | Own memberships, active family, identities, address, freshness; the purpose and address of a fresh-login or add-email code that waits, only to the session that asked for it |
| `SignOut`, `SwitchFamily` | SESSION | |
| `StartFreshLogin`, `VerifyFreshLogin` | SESSION | |
| `StartAddEmail`, `VerifyAddEmail` | FRESH | |
| `StartGoogleLink`, `UnlinkIdentity` | FRESH | |
| `ListSessions`, `EndSession`, `EndOtherSessions`, `SignOutEverywhere` | FRESH | |

`StartEmailCode`, `StartFreshLogin` and `StartAddEmail` take a `locale` (`es` or `en`) for the email.

`giftlist.family.v1.FamilyService`:

| RPC | Access | Purpose |
|---|---|---|
| `ListMembers` | SESSION | Member ID, display name and role of the members of the active family, ordered by name |
| `CreateInvitation` | ADMIN | Takes a role (`member` or `admin`) and an optional label. Returns the link, only this once, and the family name |
| `ListInvitations` | ADMIN | The pending ones: ID, role, label, creation and expiry, with the ID of the family they are of |
| `RevokeInvitation` | ADMIN | A pending one, by ID |
| `EndMemberSessions` | ADMIN | A member of the admin's family, by member ID |

The family of every `FamilyService` method is the session's active one (section 3, "Administration").

### Cookies
All are `Secure`, `HttpOnly`, `SameSite=Lax`, `Path=/` with the `__Host-` prefix. All except `__Host-session` are AEAD-encrypted (AES-256-GCM) with the cookie name as additional data and an expiry inside the ciphertext.

| Cookie | Content | Max-Age |
|---|---|---|
| `__Host-session` | Opaque 256-bit ID | The session's remaining absolute lifetime |
| `__Host-invite` | Invitation token | 1800 |
| `__Host-oidc` | `state`, `nonce`, PKCE verifier, `return_to`, purpose (sign-in or link) and, for a link, the row ID of the session it belongs to | 600 |
| `__Host-otp` | Flow ID, purpose, address and, for a fresh-login or add-email code, the row ID of its session, which a new cookie ID keeps | 600 |
| `__Host-pending` | A verified proof waiting for the next step: issuer, subject, verified address, name, time of the code | 1800 |

Clearing:
- `__Host-invite`: on acceptance, on rejection and when found invalid or expired.
- `__Host-otp`: when its code is verified, and by `CancelPendingStep`.
- `__Host-pending`: on acceptance, rejection or linking, by `CancelPendingStep`, and whenever a session is created. A Google callback of a flow of the browser replaces or deletes it, and so do an acceptance of a Google proof that ends in `FAILED` and a refused link.
- `SignOut`, `SignOutEverywhere`, `EndSession` of the current session and `EndMemberSessions` naming oneself clear all three and `__Host-session`.
- A session takes precedence over a pending proof. `RejectInvitation` only clears cookies: the invitation stays usable.

### CLI
Operator commands use `MIGRATE_DATABASE_URL` (`giftlist_owner`), so the running server cannot create families or delete users.

| Command | Behavior |
|---|---|
| `app admin bootstrap --family <name>` | Creates the family if it does not exist, revokes its unused bootstrap invitations and prints one new admin invitation link |
| `app user list` | User ID, disabled state, family, role and display name, one line per membership; no address |
| `app user disable\|enable\|delete --user <id>` | Disabling and deleting end the user's sessions and revoke the pending invitations they created |
| `app user sessions end --user <id>\|--all` | Ends one user's sessions, or all of them |
| `app user recover --user <id> --remove google\|email\|all --email <address>` | Account recovery (section 3): also ends sessions and revokes the pending invitations the user created |

### Configuration
Added to the table of spec 01:

| Variable | Used by | Meaning |
|---|---|---|
| `PUBLIC_BASE_URL` | serve, admin | Public origin. `https`, except for a loopback host |
| `COOKIE_KEY` | serve | 32 random bytes, base64 |
| `CODE_HMAC_KEY` | serve | 32 random bytes, base64 |
| `TRUSTED_PROXY_CIDR` | serve | Peers whose `CF-Connecting-IP` is trusted; empty (default) ignores the header |
| `SMTP_ADDR`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM` | serve | Mail relay (from slice B). Username and password are optional and go together |
| `SMTP_ALLOW_PLAINTEXT` | serve | `true` only for local development; otherwise STARTTLS is required |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | serve | Optional: without both, Google sign-in is off; `serve` refuses one without the other (from slice C) |
| `OIDC_ISSUER` | serve | Default `https://accounts.google.com`; only test profiles set it |

- `serve` fails on a missing required value or an invalid value, optional ones included, naming the variable and no value.
- When `PUBLIC_BASE_URL` is not a loopback host, `serve` also refuses the development keys of `compose.yaml`, `SMTP_ALLOW_PLAINTEXT=true` and an `OIDC_ISSUER` other than Google's.
- Google identities are always stored with the issuer `https://accounts.google.com` (ADR-003).
- `compose.yaml` gets development-only defaults, labelled as such, so that `mise run dev` still works on a clean checkout (spec 01, AC-18).

### Database
One or more goose migrations. IDs default to `uuidv7()`. Each migration grants `giftlist_app` exactly this (default-deny, spec 01):

| Table | Main columns and constraints | `giftlist_app` |
|---|---|---|
| `families` | `name` unique | SELECT |
| `users` | `disabled_at`, `created_at` | SELECT, INSERT |
| `memberships` | `user_id`, `family_id`, `role` (`admin`, `member`), `display_name`; unique `(user_id, family_id)` and `(id, user_id)`. Its ID is the `member_id` | SELECT, INSERT |
| `verified_addresses` | `address` primary key, `user_id`; unique `(address, user_id)` | SELECT, INSERT, DELETE |
| `identities` | `user_id`, `provider` (`google`, `email`), `issuer`, `subject`, `verified_email`; unique `(issuer, subject)` and `(user_id, provider)`; `(verified_email, user_id)` references `verified_addresses` | SELECT, INSERT, DELETE, UPDATE of `verified_email` |
| `invitations` | `family_id`, `role`, `label` (from slice F), `token_hash` unique, `created_by`, `expires_at`, `accepted_at`, `accepted_by`, `revoked_at`, `codes_sent` | SELECT, INSERT, UPDATE of the last four only |
| `sessions` | `token_hash` unique, `user_id`, `membership_id`, `created_at`, `last_seen_at`, `fresh_at`, `user_agent` (truncated); `(membership_id, user_id)` references `memberships` | SELECT, INSERT, DELETE, UPDATE of `token_hash`, `membership_id`, `last_seen_at`, `fresh_at` |
| `login_codes` | flow ID, `purpose`, `address`, `mac`, `session_id`, `expires_at`, `attempts` | SELECT, INSERT, DELETE, UPDATE of `attempts` |
| `code_sends` | `kind`, `address`, client IP or /64 prefix, `user_id`, `session_id`, `sent_at` | SELECT, INSERT, DELETE |

- Every address is stored trimmed and lowercased.
- Deleting a user cascades to memberships, identities, addresses and sessions; invitations stay, with the reference cleared. Later specs must say what happens to the data they add.
- Rows of `code_sends` older than 24 h and expired codes are deleted when the next code is requested; a code that another transaction holds is left for a later request.
- None of these tables has row-level security (decision 10).

### Email
- Sent with `net/smtp` from a background goroutine, after the response: one attempt with a deadline, no queue.
- Plain text: the code and its validity. No link and no family data.

## 3. Execution Flow & Edge Cases

### Outcome of a proof
A Google callback or a verified code is a **proof**. The first rule that matches wins. "Owner" is the user that holds the proved address in `verified_addresses`.

| # | Situation | Outcome |
|---|---|---|
| 1 | The identity's user, or the owner, is disabled | Generic sign-in failure |
| 2 | Known identity `(issuer, subject)` | Session. A pending invitation is then offered ("Join family X") |
| 3 | Google, verified address, the owner has a Google identity | "Ask the operator". If the owner also has an email identity, sign-in by code is offered |
| 4 | Google, verified address, the owner has no Google identity | Confirm with a code sent to that address, then link and open a session |
| 5 | Email code, the address has an owner but no email identity | "Sign in with Google"; in a webview, "open in browser" with the invitation |
| 6 | No valid invitation | "You need an invitation" |
| 7 | Google without `email_verified=true` | No user is created; sign-in by code is offered |
| 8 | Otherwise | "Join family X". The user is created on acceptance |

- For a known identity, row 1 looks only at its own user: the sign-in of a user whose Google address became that of a disabled user still succeeds ("Google changes a known user's address", below).
- Each Google callback of a flow of the browser replaces `__Host-pending` or deletes it, so that an old proof does not outlive what the person did next.
- The address rules (3–5) come before the invitation rule, so an existing member is not told to get an invitation. This reveals nothing to a stranger: whoever gets there has proved the address.
- `CancelPendingStep` drops a link or a join that waits, so that a person who chose the wrong account can start again without losing the invitation. It writes nothing in the database.
- A link that waits to be confirmed, like a join, is ignored when there is a session. Verifying its code needs the pending proof, the code's flow and the code to be of one address, and looks again: if by then the address has no owner, or the owner is disabled or has a Google identity, or the `subject` is taken, the outcome is `FAILED`, the code is consumed, nothing else is written and `__Host-pending` is deleted.
- Acceptance consumes the invitation, creates the rows and opens the session in one transaction. It re-checks the invitation, the identity and the address, so a change since the proof cannot create a second user for an address.
- The re-check can end in `USE_GOOGLE` or `FAILED` (a Google proof whose address is now someone else's gets `FAILED`, and `__Host-pending` is deleted); without a pending invitation the answer is `NEEDS_INVITATION`. None of the three writes anything.
- A user who is already a member of the family is told so (`AlreadyExists`), and the invitation is not consumed.

### How an outcome reaches the SPA
The rows are the values of one enum, `Outcome`: `FAILED` (1), `SIGNED_IN` (2), `ASK_OPERATOR` or `ASK_OPERATOR_OR_CODE` (3, the second when a code can be offered), `CONFIRM_LINK` (4), `USE_GOOGLE` (5), `NEEDS_INVITATION` (6), `EMAIL_UNVERIFIED` (7) and `JOIN` (8).
- `VerifyEmailCode` returns it.
- The Google callback redirects to `return_to` for `SIGNED_IN` and otherwise to `/sign-in?outcome=<value in lower case>`. Any error of a sign-in flow is `failed`. The URL holds nothing personal; `CONFIRM_LINK` and `JOIN` read their proof from `__Host-pending`.
- A link started while signed in ends at `/account?outcome=linked` or `link_refused`. Every failure of such a flow is `link_refused`, also when the user already has a Google identity. A flow whose cookie cannot be read has no known purpose and is `failed`.
- The callback of a link requires the session that started it, still fresh: `StartGoogleLink` being `FRESH` is not enough, since the flow can last 10 minutes more. A Google account without a verified address is linked without an address.
- The offer to end the other sessions calls a `FRESH` method: if the session is no longer fresh by then, it asks for a new fresh login first.

### One address, one user (at all times)
- The rule holds for every write, not only when a user is created. The database enforces it: `verified_addresses` has one owner per address, and `identities` can only reference an address of its own user.
- `verified_addresses` holds the address of the email identity and the one Google last returned with `email_verified=true`. An address no identity references is deleted in the same transaction.
- Adding an email identity, or linking Google, with an address of another user changes nothing. There is no account merge.
- A user has at most one identity per provider. Adding an email when there is one **replaces** it, in one transaction.
- **Google changes a known user's address:** sign-in always succeeds, because the key is `sub`.
  - A free address replaces the previous one.
  - An address of another user is not stored; the previous one is released and a warning with both user IDs is logged for the operator. A user left without any verified address cannot do a fresh login until the operator recovers the account.
  - An unverified address changes nothing.

### Codes
| Purpose | Sent to | Limits (rolling windows) |
|---|---|---|
| Sign-in, and confirming a link at sign-in | An address with an email identity, or any address when the request carries a valid invitation. The link case only sends to the address Google returned | Those of ADR-003 ("Send limits") |
| Fresh login | The address of the email identity, else the one Google returned | 5 per session and 20 per user per 24 h; 50 per 24 h in all |
| Adding an email | Any valid address: the code is the proof of the mailbox | 5 per user and 3 per address per 24 h; 20 per 24 h in all |

- The three budgets are separate, so no purpose can use up another's. At most 170 codes are sent per 24 h.
- The invitation limit counts only codes sent because of the invitation, to an address with no email identity.
- All codes: 8 digits from `crypto/rand`, valid 10 minutes, single use, at most 5 attempts, stored as `HMAC-SHA256(CODE_HMAC_KEY, flow ID, purpose, code)`, compared in constant time.
- Counting an attempt and consuming a code are atomic: the attempt is counted before the comparison, and only the request that deletes the code succeeds.
- A code is consumed in the same transaction as what it leads to, so a failure leaves it usable while it has attempts left.
- A code is bound to the browser by `__Host-otp`; fresh-login and add-email codes are also bound to the session.
- Checking the limits, recording the send and storing the code happen in one serialized transaction.
- A request that gets no code stores nothing and counts against nothing, but sets the cookie and answers the same. If the browser holds a live code for the same address, the cookie keeps pointing at it.
- **Accepted risk:** because only a sent code counts, someone can tell whether an address has an account: they ask for it, then ask for codes to mailboxes they control (their own, or through an unused invitation) until the client limit, and count what arrives. Counting requests that get no code would let anyone use up the limits of others.
- Every failed verification gives the same error.
- `StartEmailCode` and `VerifyEmailCode` take at least 250 ms, so that the database write that only some requests make does not show in the response time.
- An add-email code for an address of another user is sent like any other. The refusal comes after verification, so only someone who reads that mailbox learns it: `VerifyAddEmail` answers `AlreadyExists`, consumes the code, clears `__Host-otp` and changes nothing else.
- For `GetViewer`, as for `GetSignInOptions`, a code waits while the browser holds its `__Host-otp`: the answer comes from the cookie alone, so it says nothing about whether a code was sent.
- Verifying a fresh-login code looks at the user's addresses again: a code sent to an address that is no longer the one it would be sent to is refused. A user without a verified address gets `FailedPrecondition` from `StartFreshLogin`, and the page sends them to the operator.

### Sessions
- Idle timeout 30 days, absolute 90 days, limit 10 per user, ending the least recently used.
- A new session ID is issued on login, on a fresh login, on accepting an invitation while signed in, on switching family (the role can change) and after an identity change. A new login starts a new lifetime; the other rotations keep `created_at`.
- A session opened by verifying an email code, or by a link that a code confirmed, is fresh for 10 minutes from the verification. A session opened by Google is not fresh.
- The active family is the one just joined, else the oldest membership.
- Ending, disabling and deleting take effect on the next request.
- `ListSessions` returns, for each session of the user that has not expired, its row ID (never the cookie's ID), creation, last use, `User-Agent` and whether it is the current one. `EndSession` takes that row ID and answers the same `NotFound` for another user's session and a nonexistent one. Ending the current session, or all of them, clears the cookies as section 2 says ("Cookies").

### Embedded webviews
- Detected by the server from `User-Agent`: `; wv)`, `FBAN/`, `FBAV/`, `Instagram`, `Line/`, `WhatsApp`, or iPhone/iPad without `Safari/`. A heuristic; the manual matrix (section 8) judges it.
- The Google button is hidden, the token stays in the address bar, and the page offers "open in browser" (Android `intent://`, iOS instructions), a link to copy and the email code.
- The link is `PUBLIC_BASE_URL` followed by `/invite/{token}` when the browser holds a pending invitation, with the token read from `__Host-invite`, else by `/`. The server returns it only to a webview; to one whose `User-Agent` also contains `Android` it returns its `intent://` form too.
- The `intent://` form is the link with `intent` as its scheme, followed by `#Intent;scheme={scheme of the link};action=android.intent.action.VIEW;S.browser_fallback_url={the link, percent-encoded};end`. It names no package, so that Android picks the default browser (unverified: the manual matrix of section 8 judges it).

### Languages
- The interface and the emails exist in Spanish and English. The SPA takes the browser's preferred language if it is one of them, else Spanish; a switch on every page changes it, and the choice is kept on the device (`localStorage`).
- The server returns codes, never text for the interface; the SPA translates them. Emails use the `locale` of the request, else Spanish.
- Translations are typed dictionaries, so a missing text fails `tsc`; no translation library.
- Not translated: the Open Graph title (the product name), the health line of spec 01, logs and the CLI.

### Account recovery
For a lost Google account, a recreated one (new `sub`) or a lost mailbox:
- The operator confirms the person and the new address through a channel already known (in person or by phone), never only by a message from the new address.
- `app user recover` removes the identities named by `--remove`, adds or replaces the email identity, ends every session and revokes the pending invitations the user created, in one transaction. It changes nothing if the address belongs to another user.
- There is no self-service path for a lost mailbox, even while Google sign-in still works: fresh login goes to that mailbox, and skipping it would let a stolen session change identities.
- For the same reason, unlinking is refused if it would leave no verified address.

### Administration
- No `FamilyService` request carries a family ID: the family is the session's active one.
- An admin chooses the role of each invitation, `member` or `admin`; the form offers `member`. A request without a role, or with a label that is too long or has control characters, is refused with `InvalidArgument`.
- The label tells the admins whom an invitation is for: trimmed, 0–80 characters, no control characters. Only admins of the family get it. It stays with the invitation when its creator is deleted.
- `RevokeInvitation` answers the same `NotFound` for an invitation of another family, one that does not exist and one that is no longer pending.
- `EndMemberSessions` answers the same `NotFound` for a member of another family and a nonexistent ID. An admin may name themself: the cookies are then cleared as section 2 says ("Cookies").
- `app user disable`, `delete`, `sessions end` and `recover` exclude logins in flight, so that no session slips past them.
- Creating an invitation and disabling, deleting or recovering its creator exclude each other, so that none of theirs stays pending.
- `app user enable` only lets the user sign in again: ended sessions and revoked invitations do not come back.
- A member of several families changes the active one on the family page; with a single family there is no control.

### Failures
- **Google unreachable or misconfigured discovery:** the server starts, email sign-in works and a Google attempt fails with the generic error. Discovery is retried on the next attempt.
- **SMTP failure:** logged without the address or the code; the user can ask again, within the limits.
- **Database unavailable:** authentication fails closed with `Unavailable`. The invite page is still served, with status `503` and no cookie.
- **Logs** never contain tokens, codes, cookie values, addresses, DSNs or the invite path's token. Security events (sign-in result, limit reached, global breaker, session ended, identity changed, operator command) are logged with user IDs.

## 4. Decisions
Approved with the spec. 1–4 settle the gaps in ADR-003's follow-ups.

1. **One address, one user holds at all times**, enforced by the database; no account merge (section 3).
2. **The add-email code** needs a fresh session, goes to any valid address and has its own limits.
3. **Order of the outcomes:** the table in section 3. Address rules before the invitation rule; "ask the operator" before linking.
4. **A lost mailbox is recovered by the operator**, with the same command as a lost Google account.
5. **Requests with neither `Origin` nor `Sec-Fetch-Site` are rejected**, except `HealthService.Check`, which has no effects and which `app healthcheck` calls without them.
6. **`Check` keeps reporting the database status** to anonymous callers: `status` already follows the database, so hiding `database` would hide nothing.
7. **Access is declared in the proto** and denied by default.
8. **The first admin joins through an invitation** printed by `bootstrap`, so no user is created any other way.
9. **A code that signs a user in also makes the session fresh.** ADR-003 asks for an email code verified in the last 10 minutes, and that one is.
10. **No row-level security on these tables:** they are read before the member is known. Minimal grants and the viewer scope protect them. The per-request `app.member_id` transaction of ADR-004 arrives with the first table that has policies.
11. **"5 per session" for fresh-login codes is read as per 24 h:** a lifetime limit would block a 90-day session for good.
12. **Rate limits live in PostgreSQL**, so a restart does not reset them.
13. **Interface and emails are in Spanish and English** (section 3, "Languages"). `AGENTS.md` records it as an exception to English-only repository text.
14. **Development mail and identity provider:** [Mailpit](https://mailpit.axllent.org/) in `compose.yaml` from slice B, and `mock-oauth2-server` (version in ADR-003) under a test profile from slice D. Approving this spec approves these two infrastructure changes. The first Mailpit version, chosen in slice B, was v1.35.1 (the [releases page](https://github.com/axllent/mailpit/releases) dated it 13 December, without a year; accessed 2026-12-28); `compose.yaml` holds the current pin. Go integration tests use an in-process SMTP sink.
15. **An admin invites members or admins.** A role cannot be changed later from the app, and a second admin needs no operator.
16. **Disabling, deleting or recovering a user revokes the pending invitations they created.** Their links stop working, also one that whoever held a lost account kept, and a pending invitation without a creator is always a bootstrap one.
17. **The family switch is part of slice F:** the family page shows the active family, so a member of several needs to change it.
18. **Invitations carry an optional label:** the link is shown once, and pending invitations could not be told apart otherwise.

**Unverified, to check in the slice named:** the email provider's daily quota against 170 (B).

**Checked in slice D** (2026-12-29, observed by the agent in a `mise run e2e` run, Chromium only): the browser stores the `Secure` `__Host-` cookies from `http://127.0.0.1`, and one issuer URL, `http://mock-oidc:<port>/default`, serves both the app container and the browser, which resolves the name with `--host-resolver-rules`. Safari stays with 02-MV-01.

**Mail quota against 170 (slice B, accessed 2026-12-28):** the free plan of Resend allows [100 emails per day](https://resend.com/pricing), which is not enough. That of Brevo is said to allow 300 per day, **unverified**: seen only in a search result, and its help page answered 403. The provider is chosen before the manual verification of section 8, and justified in the commit body (ADR-003).

## 5. Acceptance Criteria

### Slice A: sessions and request guard
- **AC-01** Given an empty database, when the migrations run up, down and up, then each succeeds and `giftlist_app` holds exactly the grants of section 2 for the tables that exist.
- **AC-02** Given a new session, when it is inspected, then its ID has 256 bits from a CSPRNG, only its hash is stored, the cookie has the attributes of section 2 and every request looks the session up on the server; and given an unreachable database, when a session method is called, then it fails with `Unavailable`.
- **AC-03** Given a browser with a session, when they log in again, then the previous ID is refused.
- **AC-04** Given a session, when 30 days pass without a request, or 90 days pass since login whatever the activity, then it is refused.
- **AC-05** Given a user with 10 sessions, when they log in again, even concurrently, then at most 10 remain and the least recently used one is gone.
- **AC-06** Given a session, when the user signs out, then the same cookie is refused.
- **AC-07** Given a mutating request that is cross-origin, or has neither `Origin` nor `Sec-Fetch-Site`, when it arrives, then it gets `403` and changes nothing; and `HealthService.Check` without those headers still answers.
- **AC-08** Given the proto files, when they are inspected, then every method declares its access; and given a method without one, when it is called, then it is denied.
- **AC-09** Given a signed-in member of two families, when they switch family, then the viewer scope changes and a new session ID replaces the old one; when they name a family they do not belong to, or send IDs in any request, then the scope still comes from the session and the foreign family is indistinguishable from a nonexistent one.
- **AC-10** Given a fresh installation, when it is inspected, then there is no user, password, hint or secret question; and when `app admin bootstrap` runs, then it prints one admin invitation and creates no user.
- **AC-11** Given any response, log line or security event of slice A, when it is inspected, then the headers are as section 2 says, the event carries user IDs and no token, code, cookie value or address appears in a log.
- **AC-12** Given a missing, malformed or short `COOKIE_KEY`, `CODE_HMAC_KEY` or `PUBLIC_BASE_URL`, when `serve` starts, then it exits non-zero naming the variable and no value; and given a non-loopback `PUBLIC_BASE_URL`, when it starts with a development key, then it does the same.

### Slice B: invitations and email code
- **AC-13** Given any token, when `GET /invite/{token}` is called any number of times, then no server state changes, the body is the same generic page, only a valid token sets `__Host-invite`, the response has `Referrer-Policy: strict-origin`, `Cache-Control: private, no-store` and the CSP of section 2, and no log line holds the token.
- **AC-14** Given a new invitation, when it is stored, then its token has 256 random bits, only its hash is kept and it expires in 14 days; and when a pending one is accepted concurrently, then exactly one membership comes from it, while a used, revoked or expired one gives none.
- **AC-15** Given a code request, when a code is issued, then it has 8 digits from `crypto/rand` and only its HMAC is stored.
- **AC-16** Given a code, when it is used after 10 minutes or a second time, also concurrently, then it is refused.
- **AC-17** Given a code requested by one browser, when another browser submits it, then it is refused.
- **AC-18** Given a code, when 5 wrong attempts were made, also concurrently, then no further attempt is evaluated and the right code is refused too; and a new code for the same address can still be requested and used.
- **AC-19** Given each sign-in send limit, when requests reach it, concurrently or not, then no further code is sent; and requests that get no code never count; reaching a limit, including the global breaker, logs a security event.
- **AC-20** Given a request that gets a code and one that does not, when the responses are compared, then status, body and cookie names and attributes are equal, and the response does not wait for the mail relay.
- **AC-21** Given `CF-Connecting-IP`, when the peer is inside `TRUSTED_PROXY_CIDR`, then it is the client IP; otherwise it is ignored. IPv6 clients are counted by /64.
- **AC-22** Given an address with unprintable characters, when a code is requested, then it is refused; and given a pending code, when the code page loads, then `GetSignInOptions` returns its address so the page can repeat it.
- **AC-23** Given two browsers with codes for one address, when one asks again, then only its own earlier code stops working.
- **AC-24** Given a valid invitation and a new proof, when `AcceptInvitation` has not been called, then no user row exists; and given an existing user, when they accept, then it only adds a membership and issues a new session ID, and is refused without consuming the invitation if they are already a member. Acceptance, rejection and sign-out clear the cookies as section 2 says, and a session takes precedence over a pending proof.
- **AC-25** Given each situation of rows 1, 2, 5, 6 and 8 of the outcome table for the email pathway, when the code is verified, then the outcome is that row's.
- **AC-26** Given a non-loopback `PUBLIC_BASE_URL` with `SMTP_ALLOW_PLAINTEXT=true`, when `serve` starts, then it refuses; and given a mail relay that fails, hangs or offers no STARTTLS when it is required, when a code is requested or the server shuts down, then nothing is sent in plain text, the response is unchanged, shutdown stays within 10 s, and the logs and security events of slice B hold user IDs and no token, code or address.
- **AC-27** Given a code request with `locale` `es` or `en`, when the email is sent, then it is in that language; without one, in Spanish.

### Slice C: Google
- **AC-28** Given a Google flow, when the callback has a wrong `state`, a wrong PKCE verifier, or a missing or expired flow cookie, then no session is created; and the cookie is deleted in every outcome.
- **AC-29** Given an ID token with a wrong or missing `nonce`, when the callback runs, then sign-in fails.
- **AC-30** Given an ID token with a wrong signature, or expired, when the callback runs, then sign-in fails.
- **AC-31** Given a non-loopback `PUBLIC_BASE_URL` with another `OIDC_ISSUER`, when `serve` starts, then it refuses; and given a discovery document that cannot be reached or whose issuer differs from the configured one, when `serve` starts and a user tries Google, then the server runs, the attempt fails, email sign-in works and a later attempt retries discovery.
- **AC-32** Given an ID token whose `aud` is not exactly the client ID, including one with an extra audience, when the callback runs, then sign-in fails.
- **AC-33** Given a callback whose `iss` parameter is wrong, or missing while the provider advertises it, when the callback runs, then sign-in fails.
- **AC-34** Given a returning Google user, when they sign in, then they are found by `(issuer, subject)` even if their address changed, and the stored issuer is `https://accounts.google.com` even if the token omits the scheme; and the same `subject` under the Google and email-code issuers is two different identities.
- **AC-35** Given a Google flow, when sign-in completes, then no Google token is stored, logged or sent to the browser, the scopes requested are exactly `openid email profile`, and the callback's headers and log lines are as section 2 and section 3 ("Failures") say.
- **AC-36** Given each situation of rows 1–4 and 6–8 of the outcome table for Google, when the callback completes, then the outcome is that row's.
- **AC-37** Given row 4, when the code sent to the proof's address is verified, then the identity is linked and the pending proof cleared; without it, or with a code of another purpose or address, nothing is linked and no session exists.
- **AC-38** Given a known Google user whose address changed, when the new one is free, then it replaces the old one; when it belongs to another user, then sign-in succeeds, it is not stored, the old one is released and a warning is logged.
- **AC-39** Given the service contract and routes, when they are enumerated, then the only ways to get a session are the Google and email-code pathways of ADR-003, and both apply the same signup policy and session rules.
- **AC-40** Given an app session, when it is signed out, then nothing is asked of Google; and nothing about the Google session extends or ends the app session.
- **AC-41** Given a `return_to` that is not a local path, including protocol-relative and backslash forms, when the callback runs, then the callback redirects to `/`.

### Slice D: sign-in UI
- **AC-42** Given any page, when it loads, then no code is sent and no Google redirect starts until the user presses a button or submits a form.
- **AC-43** Given the invite page, when it loads outside a webview, then the token leaves the address bar; in a webview it stays.
- **AC-44** Given an embedded webview `User-Agent`, when the sign-in page loads, then the Google button is not shown, and "open in browser" and the copy link carry the pending invitation.
- **AC-45** Given any signed-in page, when the user looks for it, then it shows a sign-out control, and after using it the query cache is empty.
- **AC-46** Given each outcome of the outcome table, when the SPA receives it, then it shows that outcome's page with the next action.
- **AC-47** Given the test stack, when Playwright joins with an invitation, reloads and signs out, by each pathway, then every step succeeds.
- **AC-48** Given a browser that prefers English or Spanish, when the SPA first loads, then it uses that language, else Spanish; and when the user switches, then every page changes, the choice survives a reload and code requests carry it.
- **AC-65** Given a link or a join that waits, when the person chooses to use another account, then `__Host-pending` and `__Host-otp` are deleted, the database is unchanged and a pending invitation stays usable; and every Google sign-in asks for the account chooser.
- **AC-66** Given a browser that is not a webview, when `GetSignInOptions` answers, then it holds no "open in browser" link; given a webview, then the links have the form of section 3 ("Embedded webviews"); and the name Google gave is returned only while the pending step is `JOIN`.

The health status of spec 01 (AC-16, AC-19) stays on `/`.

### Slice E: account
- **AC-49** Given a session without an email code verified in the last 10 minutes, including one just opened by Google, when a `FRESH` method, or a test-only method declared `ADMIN`, is called, then it is refused; after verifying a code, only that session passes.
- **AC-50** Given a session, when a fresh login succeeds, then the session ID changes, the old one is refused and the absolute lifetime is unchanged; a code sent to an address that is no longer the one for fresh login is refused, and a user without a verified address gets `FailedPrecondition` when they ask for one.
- **AC-51** Given the fresh-login limits, when they are reached, then no code is sent; and requests without a session never consume them.
- **AC-52** Given a code of one purpose or session, when it is submitted to another, then it is refused.
- **AC-53** Given a fresh session, when an address is added or replaced, then the identity changes only after the code sent to that address is verified, the add-email limits apply and no sign-in or fresh-login budget is consumed.
- **AC-54** Given an address of another user, when it is added or linked, also concurrently, then exactly one user holds it and the other's data is unchanged; a verified add-email code for it gets `AlreadyExists`, is consumed and clears `__Host-otp`.
- **AC-55** Given a fresh session, when the user links Google, then the identity is linked only if the callback arrives with that same session while it is still fresh, and neither the `subject` nor the verified address belongs to someone else; every other callback of that flow ends at `link_refused` and changes nothing, and an unverified address is not stored.
- **AC-56** Given a fresh session, when unlinking would leave no identity or no verified address, then it is refused.
- **AC-57** Given an identity change, when it completes, then the session ID changes, the previous one is refused, a security event is logged, the user is offered to end the other sessions, and accepting, after a new fresh login if needed, ends all but the current one.
- **AC-58** Given a fresh session, when the user lists sessions, then they see only their own, with what section 3 ("Sessions") lists, and can end any of them, or all; another user's session gets the same `NotFound` as a nonexistent one, and ending the current one clears the cookies.
- **AC-67** Given a fresh-login or add-email code that waits, when the account page loads again, then `GetViewer` returns its purpose and address only to the session that asked for it, and `GetSignInOptions` returns the address of no code of those purposes.

### Slice F: administration
- **AC-59** Given an admin, after a fresh login, when they create (with a role and an optional label), list or revoke invitations, then only their family's are affected, and an accepted one gives the role chosen; a member, or an admin of another family, cannot. A request without a role or with an invalid label gets `InvalidArgument`, and revoking another family's invitation, a nonexistent one or one no longer pending gets the same `NotFound`.
- **AC-60** Given an admin, when they end a member's sessions, then all of that person's sessions end; a member of another family gets the same `NotFound` as a nonexistent ID.
- **AC-61** Given the operator command, when it names a user or `--all`, then those sessions end; the command is logged as a security event.
- **AC-62** Given a user who is disabled or deleted, when they use a session or try to sign in, also while the command runs, then their sessions are refused and neither pathway gives them a new one; the command is logged as a security event.
- **AC-63** Given a user who lost a Google account or a mailbox, when the operator runs `app user recover`, then the new address signs in, the removed identities do not, every session ends, the pending invitations they created are revoked and a `--remove` value is required; with another user's address, nothing changes; the command is logged as a security event.
- **AC-64** Given any member, when they list members, then each entry holds only member ID, display name and role: no address, timestamp field or activity. The ID (UUIDv7) does reveal when the membership was created, which is accepted.
- **AC-68** Given a member of several families, when they choose another on the family page, then it shows that family and nothing of the previous one; given a single family, then there is no control to choose.
- **AC-69** Given pending invitations of a user, when the operator disables, deletes or recovers them, also while the user creates one, then none of those can be accepted any more, and the invitations of others stay usable.
- **AC-70** Given the operator, when they run `app user list`, then it shows what section 2 ("CLI") lists and no address; and when they enable a disabled user, then that user can sign in again, and no ended session or revoked invitation comes back.

## 6. Slices and merge order
One short-lived branch and PR per slice, in this order; each leaves `main` green.

| Slice | Branch | When it closes |
|---|---|---|
| A | `feat/02a-sessions` | Schema, sessions, guard, `bootstrap`. Nobody can sign in yet |
| B | `feat/02b-email-code` | First complete pathway, through the API |
| C | `feat/02c-google` | Second pathway, tested with `mock-oauth2-server` |
| D | `feat/02d-sign-in-ui` | First usable version; adds TanStack Router |
| E | `feat/02e-account` | Fresh login, identities and own sessions, with their UI |
| F | `feat/02f-administration` | Invitations from the app and the operator commands, with their UI |

- E precedes F because admin actions need a fresh login. Until F only `bootstrap` invites, so **the app is not opened to the family before F**; no feature flag is needed, because there is no deployment yet.
- B is the largest. If it passes two days, the send limits (AC-19, AC-21) become a second PR, merged before D.
- Dependencies (`coreos/go-oidc`, `golang.org/x/oauth2`, TanStack Router) are covered by ADR-003 and ADR-002.
- The spec stays Approved until F merges.

## 7. Test Plan
Test names carry the spec and AC, for example `TestSession_02AC04_IdleTimeout` and `test('02AC47 …')`, so they do not collide with spec 01. Time is injected, never slept. Limits and concurrency run against real PostgreSQL.

| ACs | Level | Where |
|---|---|---|
| AC-01 | integration | `db/`, `internal/migrate` |
| AC-02, AC-03, AC-04, AC-05, AC-06, AC-09 | unit and integration | `internal/auth` |
| AC-07, AC-08, AC-11 | unit, `httptest` | `internal/server` |
| AC-10, AC-12 | unit and integration | `internal/config`, `cmd/app` |
| AC-13, AC-14, AC-24, AC-25 | integration | `internal/auth`, `internal/server` |
| AC-15, AC-16, AC-17, AC-18, AC-19, AC-20, AC-22, AC-23, AC-26, AC-27 | unit and integration, SMTP sink | `internal/auth`, `internal/mail`, `internal/config`, `internal/server` |
| AC-21 | unit, table-driven | `internal/server`, `internal/config` |
| AC-28, AC-29, AC-30, AC-31, AC-32, AC-33, AC-35, AC-41 | unit with an in-process provider; the real code path against `mock-oauth2-server` | `internal/auth`, `internal/server`, `internal/config` |
| AC-34, AC-36, AC-37, AC-38, AC-39, AC-40 | integration | `internal/server` |
| AC-42, AC-43, AC-45, AC-46, AC-48 | Vitest | `web/` |
| AC-44 | unit (Go, the `User-Agent` list) and Vitest | `internal/auth`, `web/` |
| AC-66 | integration | `internal/server` |
| AC-65 | unit (the authorization request); integration; Vitest for the UI | `internal/auth`, `internal/server`, `web/` |
| AC-47 | e2e | `web/e2e` (`mise run e2e`, local only) |
| AC-49, AC-50, AC-51, AC-52, AC-53, AC-54, AC-55, AC-56, AC-57, AC-58, AC-67 | integration; Vitest for the UI | `internal/auth`, `internal/server`, `web/` |
| AC-59, AC-60, AC-64 | integration; Vitest for the UI | `internal/family`, `internal/server`, `web/` |
| AC-61, AC-62, AC-63, AC-69, AC-70 | integration | `cmd/app`, `internal/server` |
| AC-68 | Vitest | `web/` |

## 8. Manual verification (not an AC; does not gate CI)
After slice D and before Implemented, on real phones through a Cloudflare Tunnel, with a real Google OAuth client and mail provider. Record date, versions and result here.

- **02-MV-01:** Safari: both pathways, session kept.
- **02-MV-02:** iOS: email code, interstitial, and an in-app browser if one can be had.
- **02-MV-03:** reloading the code page on a phone.
- **02-MV-04:** in a webview: the Google button is hidden, the token stays in the address bar and the menu "open in browser" carries the invitation; on Android, the page's own "open in browser" opens the default browser.

## 9. ASVS traceability
| Requirement | AC | Requirement | AC |
|---|---|---|---|
| 6.1.1 | 19 | 7.1.3 | 40 |
| 6.1.3 | 39 | 7.2.1 | 02 |
| 6.3.1 | 18, 19 | 7.2.2 | 02 |
| 6.3.2 | 10 | 7.2.3 | 02 |
| 6.3.4 | 39 | 7.2.4 | 03, 50 |
| 6.4.1 | 14 | 7.3.1 | 04 |
| 6.4.2 | 10 | 7.3.2 | 04 |
| 6.5.1 | 16 | 7.4.1 | 06 |
| 6.5.3 | 15 | 7.4.2 | 62 |
| 6.5.4 | 15 | 7.4.3 | 57 |
| 6.5.5 | 16 | 7.4.4 | 45 |
| 6.6.2 | 17 | 7.4.5 | 60, 61 |
| 6.6.3 | 18 | 7.5.1 | 49 |
| 6.8.1 | 34 | 7.5.2 | 58 |
| 6.8.2 | 30 | 7.6.1 | 40 |
| 6.8.4 | 49 | 7.6.2 | 42 |
| 7.1.1 | 04 | 10.1.1 | 35 |
| 7.1.2 | 05 | 10.1.2 | 28 |
| 10.2.1 | 28 | 10.5.3 | 31 |
| 10.5.1 | 29 | 10.5.4 | 32 |
| 10.5.2 | 34 | | |

## 10. Out of scope
- Wish lists, claims, RLS policies and the metamorphic zero-leakage test.
- Passkeys, a second factor, account merging, self-service recovery.
- Removing a member from a family, changing roles, creating families from the app.
- The deployment target, the choice of mail provider (justified in the commit body, ADR-003), DNS for SPF/DKIM/DMARC and publishing the Google OAuth app.
