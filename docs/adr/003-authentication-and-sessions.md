# ADR-003: Authentication, Family Authorization and Sessions

- **Status:** Proposed (provisional: becomes Accepted only after the 1-day auth spike and the OWASP ASVS checklist pass)
- **Date:** 2026-12-19
- **Supersedes:** none

## Context
The stack is Go + ConnectRPC + React SPA ([ADR-002](002-technology-stack.md)). Relatives arrive on their phones from WhatsApp links, mostly with Google accounts but not all of them. The app needs:
- login with Google (OIDC) and a fallback for relatives without a Google account;
- family-group authorization, kept separate from identity;
- invitations shared over WhatsApp;
- secure sessions;
- a test strategy that does not depend on real Google accounts.

The app is public at a subdomain of `alvarogonzalezalvarez.com`, reached through Cloudflare Tunnel.

Facts that shape the design (accessed 2026-12-19):
- **Google identifiers:** Google documents `sub` as unique among Google accounts, never reused and never changed, while the email can change. Google recommends keying users on `sub`.
- **Embedded webviews:** Google has blocked OAuth in embedded webviews (Android WebView, WKWebView) since 2021-09-30, returning `403 disallowed_useragent`. Chrome Custom Tabs and SFSafariViewController are allowed.
- **WhatsApp link handling (to be verified in the spike):** press reports say WhatsApp opens most links in the system browser today. An in-app browser for business links has been tested, and an optional in-app browser for all links on iOS was spotted in development in October 2026; how it is implemented is unknown.
- **Link previews:** WhatsApp fetches shared URLs (GET) to build previews.
- **Google scopes:** `openid email profile` are non-sensitive scopes, so app verification is not required. Apps in Testing status that request only these scopes are not subject to the test-user list or the 7-day grant expiry.

## Decision Drivers
- No security-critical shortcuts. Everything is testable without real Google accounts.
- Works from WhatsApp on Android and iOS, including a degraded path for embedded webviews.
- Identity is separate from family authorization; the zero-leakage policy ([ADR-004](004-data-model-occasions-claims.md)) is an authorization concern.
- Minimal operations on the DS920+, whose 20 GB RAM is shared with a live site and MongoDB.
- Learning value balanced against owning security code (time-boxed, per ADR-002).

## Alternatives Evaluated
### 1. In-app OIDC client + email OTP (custom, on vetted primitives)
Built on `coreos/go-oidc` v3.22.0 (2026-12-03) and `golang.org/x/oauth2` v0.38.0 (2026-11-06), with server-side sessions stored in PostgreSQL and an email-OTP module using a transactional SMTP provider.
- **Pros:**
  - No extra container.
  - Full control of identity linking, invitations and session policy.
  - The whole flow lives in the repo, so specs and tests cover it.
  - High learning value.
- **Cons:**
  - Security-critical code is owned in-house: PKCE, nonce, CSRF, OTP brute-force limits, session rotation and identity linking.
  - Email deliverability (SPF/DKIM/DMARC) has to be set up for the domain.

### 2. Lightweight self-hosted IdP container (federating Google, providing email/OTP or passkeys)
- **Pros:**
  - Less in-house security code.
  - Mature session and login UX.
  - Additional providers come cheaply.
- **Cons:**
  - Another stateful service to operate, back up and upgrade on the NAS.
  - Login hops through a second domain and UI, which adds friction inside in-app browsers.
  - The family and invitation model still has to live in the app.
  - Fewer IdPs fit the "Google + email OTP, tiny footprint" combination; this needs evaluation.

### 3. Managed identity SaaS
- **Pros:** least code.
- **Cons:** vendor lock-in and cost, and personal data leaves the self-hosted boundary. Little learning value.

## Decision
**Provisionally adopt option 1**, subject to a **1-day spike plus security review** (ADR-002 condition). If the spike fails the review, adopt option 2; the IdP is selected in a superseding ADR.

### Identity
- `users` holds the person. `identities(user_id, provider, issuer, subject)` is unique on `(issuer, subject)`.
  - For Google the key is `(https://accounts.google.com, sub)`.
  - Email OTP identities use the fixed issuer constant `urn:giftlist:email-otp` and `subject` = the trimmed, lowercased address. There is no dot or plus-tag normalization, because providers treat those differently.
- Email is an attribute, never a key. Authorization never depends on the email domain.
- **Identity linking (anti-takeover):**
  - No silent auto-linking by email.
  - A Google identity can be linked to an existing email-OTP user only while that user is logged in, or when Google returns `email_verified=true` for the same address *and* the user confirms with a fresh OTP.
  - Unlinking requires that at least one identity remains.

### Family authorization
- `families` and `memberships(user_id, family_id, role ∈ {admin, member}, display_name)`.
  - Every application service receives an explicit viewer scope `(user_id, member_id, family_id)` derived from the session, never from client input.
  - The zero-leakage audience decision (owner vs viewer) is made only from this scope.
- **Invitations:**
  - An admin creates an invite: a 256-bit random token stored as a SHA-256 hash, with an expiry (default 14 days), a max-use count and revocation.
  - The invite link is shared over WhatsApp.
  - `GET /invite/{token}` is side-effect free. It shows a generic preview: Open Graph tags carry no family data beyond a generic title.
  - Acceptance is an authenticated `POST`, so link-preview crawlers cannot consume tokens.
  - **Token hygiene on the invite page:**
    - `GET /invite/{token}` responds with `Referrer-Policy: no-referrer`.
    - It stores the token AEAD-encrypted (server key) in a `__Host-invite` cookie: `Secure`, `HttpOnly`, `SameSite=Lax`, `Path=/`, `Max-Age=1800`.
    - The SPA immediately strips the token from the URL with `history.replaceState`.
  - **Surviving the login redirect:** after Google or OTP login, the app reads `__Host-invite`, shows "Join family X" and accepts with an authenticated `POST`. The cookie is cleared on acceptance, rejection or expiry.
- **Signup policy: invite-only.**
  - A `users` row is created only when a valid invite is accepted. The first admin is bootstrapped with a CLI/config command.
  - A successful Google or OTP login for an unknown identity without a pending invite ends on a generic "you need an invitation" page, and no user is created.

### Login flows
- **Google:**
  - OIDC Authorization Code + PKCE (S256) + `state` + `nonce`.
  - Full-page redirect only: no popups, no One Tap, no FedCM. ID token validated by go-oidc (signature, `iss`, `aud`, `exp`, `nonce`).
  - Scopes `openid email profile`; no refresh tokens are stored.
  - **Redirect state:**
    - `state`, `nonce`, the PKCE `code_verifier` and `return_to` live in a short-lived `__Host-oidc` cookie for the duration of the redirect.
      - Attributes: `Secure`, `HttpOnly`, `SameSite=Lax` (required so the cookie is sent on the cross-site top-level callback GET from Google), `Path=/`, `Max-Age=600`.
      - Content: one cookie per flow, AEAD-encrypted with a server key.
    - The callback rejects a missing, expired or mismatched cookie and deletes it in every outcome.
- **Email OTP (fallback):**
  - A 6-digit code, valid 10 minutes, single use.
  - Stored as HMAC-SHA256 with a server-side key (a secret from the environment) and compared in constant time.
  - **Who receives codes:** only addresses that already have an email identity, or a request that carries a pending `__Host-invite` cookie.
    - Every other request gets the same response and no email is sent.
    - Responses are uniform and do not reveal whether an account exists.
  - **Send limits:**
    - per email: 3 per 15 min and 10 per 24 h;
    - per client IP: 10 per hour;
    - global: 100 per day, a circuit breaker that stops sending and logs an alert. This protects the SMTP reputation and quota.
  - **Verification limits:** 5 attempts per code and 20 per email per day.
  - **Client IP behind Cloudflare Tunnel:**
    - The IP comes from `CF-Connecting-IP`, trusted only when the request arrives from the cloudflared connector: the app port is reachable only on the internal Docker network, where cloudflared is the sole ingress.
    - Otherwise the socket peer address is used and the header is ignored.
  - The code is typed in the *same* browser context, so it works inside in-app browsers. Magic links are rejected because they open in a different browser and cookie jar.
- **In-app browser handling (behavior of WhatsApp's in-app browsers to be verified in the spike):**
  - Detect known embedded-webview user agents.
  - Show an interstitial with "Open in browser" (Android `intent://` to the default browser; iOS instructions) and offer the OTP path, which works in webviews.

### Sessions
- Server-side sessions in PostgreSQL. The cookie holds an opaque 256-bit ID; only its hash is stored.
- Cookie: `__Host-session`, `Secure`, `HttpOnly`, `SameSite=Lax`, `Path=/`. `Strict` would drop the cookie on arrival from WhatsApp links.
- Rotate the session ID on login and on privilege change. Idle timeout 30 days, absolute 90 days; logout and "sign out everywhere" revoke server-side.
- **CSRF:**
  - Connect unary calls are `POST` with `application/json` or `application/proto`, so browsers send a CORS preflight; no CORS is allowed.
  - Additionally enforce an `Origin` / `Sec-Fetch-Site` check on all mutations.
- Responses carrying personal data set `Cache-Control: private, no-store` (see ADR-004).

### Test strategy
- **Unit:** table-driven tests of authorization policies, invitation lifecycle, OTP limits and the identity-linking rules.
- **Integration:**
  - `navikt/mock-oauth2-server` (8.1.0, 2026-12-14) runs in testcontainers-go and exercises the real OIDC code path (discovery, JWKS, PKCE, nonce, error cases).
  - A fake SMTP sink captures OTP codes.
- **E2E:** Playwright against the mock IdP. There is no production login backdoor; test-only configuration lives in the test profile.
- **Manual:** a device matrix of Android and iOS × WhatsApp in-app browser on/off × Google and OTP. This is a spike before the auth spec is Approved.

## Consequences
- **Positive:**
  - A login flow that is fully reviewable in the repo and testable without Google.
  - Robust behavior from WhatsApp, with a webview-safe fallback.
  - A clean separation between identity and family authorization.
- **Negative / trade-offs:**
  - In-house ownership of security-critical code.
  - An SMTP provider dependency plus DNS work for SPF/DKIM/DMARC.
  - Long-lived sessions trade some security for UX on shared family devices (mitigated by revocation and per-device session listing).
- **Follow-ups:**
  - Auth spike and security review (OWASP ASVS L2 auth/session chapters as checklist).
  - WhatsApp device-matrix spike.
  - Choose the transactional email provider (minor; justify in the commit body).
  - Google Cloud OAuth client with production redirect URIs on the subdomain.
  - Passkeys reconsidered later.
  - Publish the Google OAuth app to production status to remove the testing warning shown to users.

## References
All accessed 2026-12-19.

**Google identity:**
- OpenID Connect reference (`sub`): https://developers.google.com/identity/openid-connect/reference
- Sign in with Google best practices: https://developers.google.com/identity/siwg/best-practices
- OAuth in embedded webviews: https://developers.googleblog.com/2021/06/upcoming-security-changes-to-googles-oauth-2.0-authorization-endpoint.html
- Manage app audience (Testing status): https://support.google.com/cloud/answer/15549945
- Sensitive scope verification: https://developers.google.com/identity/protocols/oauth2/production-readiness/sensitive-scope-verification

**Cloudflare:**
- HTTP request headers (`CF-Connecting-IP`): https://developers.cloudflare.com/fundamentals/reference/http-headers/

**WhatsApp in-app browser:**
- Android beta (business links): https://wabetainfo.com/whatsapp-beta-for-android-2-25-14-10-whats-new/
- iOS in-app browser in development: https://9to5mac.com/2026/10/19/whatsapp-may-soon-let-iphone-users-open-any-link-in-an-in-app-browser/

**Libraries and test tools:**
- coreos/go-oidc: proxy.golang.org (v3.22.0)
- navikt/mock-oauth2-server releases: https://github.com/navikt/mock-oauth2-server/releases
