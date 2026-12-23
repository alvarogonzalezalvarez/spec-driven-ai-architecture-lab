# ADR-003: Authentication, Family Authorization and Sessions

- **Status:** Accepted (2026-12-23, after the auth spike and the OWASP ASVS review)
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
- **Embedded webviews:** Google has blocked OAuth in embedded webviews (Android WebView, WKWebView) since 2021-09-30, returning `403 disallowed_useragent`. Chrome Custom Tabs and SFSafariViewController are allowed. The block did not apply in the one webview tried (see [Spike results](#spike-results)).
- **WhatsApp link handling** (what the spike observed is in [Spike results](#spike-results)): press reports say WhatsApp opens most links in the system browser today. An in-app browser for business links has been tested, and an optional in-app browser for all links on iOS was spotted in development in October 2026; how it is implemented is unknown.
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
**Adopt option 1.** It was provisional on a 1-day spike plus security review (ADR-002 condition); both are done (see [Spike results](#spike-results) and the [review](../security/asvs-auth-review.md)).

### Identity
- `users` holds the person. `identities(user_id, provider, issuer, subject)` is unique on `(issuer, subject)`.
  - For Google the key is `(https://accounts.google.com, sub)`.
  - Email OTP identities use the fixed issuer constant `urn:giftlist:email-otp` and `subject` = the trimmed, lowercased address. There is no dot or plus-tag normalization, because providers treat those differently.
- Email is an attribute, never a key. Authorization never depends on the email domain.
- **Identity linking (anti-takeover):**
  - No silent auto-linking by email.
  - A Google identity can be linked to an existing email-OTP user only while that user is logged in, or when Google returns `email_verified=true` for the same address *and* the user confirms with a fresh OTP.
  - A signed-in user can add an email-code identity by verifying a code sent to that address, after a [fresh login](#fresh-login).
  - Unlinking requires that at least one identity remains.
- **One address, one user:** no pathway creates a user for a verified address that already belongs to one (trimmed, lowercased comparison).
  - Google login, address of an email-code user: the linking rule above applies.
  - Email code, address of a user with only a Google identity: they are asked to sign in with Google, in a webview after opening the browser with the link that carries the invitation.
  - Google login with a new `sub`, address of a Google user: they are told to ask the operator.
- **Account recovery:** for a user who lost their Google account, or recreated it (a new `sub`), an operator command removes the old identity, adds an email-code identity for an address confirmed with them, and ends their sessions. Family admins cannot do this.

### Family authorization
- `families` and `memberships(user_id, family_id, role ∈ {admin, member}, display_name)`.
  - Every application service receives an explicit viewer scope `(user_id, member_id, family_id)` derived from the session, never from client input.
  - The zero-leakage audience decision (owner vs viewer) is made only from this scope.
- **Invitations:**
  - An admin creates an invite for **one person**: a 256-bit random token stored as a SHA-256 hash, **single use**, with an expiry (default 14 days) and revocation. Accepting it consumes it (ASVS 6.4.1).
  - The invite link is shared over WhatsApp.
  - `GET /invite/{token}` is side-effect free. It shows a generic preview: Open Graph tags carry no family data beyond a generic title.
  - Acceptance is an authenticated `POST`, so link-preview crawlers cannot consume tokens.
  - **Token hygiene on the invite page:**
    - `GET /invite/{token}` responds with `Referrer-Policy: strict-origin`: `Referer` never carries the token, and form posts still send `Origin`, which `no-referrer` turns into `null` ([Fetch standard](https://fetch.spec.whatwg.org/#append-a-request-origin-header); not tried in the spike).
    - Request logs replace the token in the path.
    - It stores the token AEAD-encrypted (server key) in a `__Host-invite` cookie: `Secure`, `HttpOnly`, `SameSite=Lax`, `Path=/`, `Max-Age=1800`.
    - The SPA immediately strips the token from the URL with `history.replaceState`, **except in embedded webviews**. There the token stays, so that the menu "open in browser" carries the invitation; the price is that it stays in the webview's history until it is used or expires.
  - **Surviving the login redirect:** after Google or OTP login, the app reads `__Host-invite`, shows "Join family X" and accepts with an authenticated `POST`. The cookie is cleared on acceptance, rejection or expiry.
- **Signup policy: invite-only.**
  - A `users` row is created only when a valid invite is accepted. A Google account without `email_verified=true` cannot create one. The first admin is bootstrapped with a CLI/config command.
  - A successful Google or OTP login for an unknown identity without a pending invite ends on a generic "you need an invitation" page, and no user is created.

### Login flows
- **Google:**
  - OIDC Authorization Code + PKCE (S256) + `state` + `nonce`.
  - Full-page redirect only: no popups, no One Tap, no FedCM. go-oidc validates the ID token's signature, `iss`, `aud` and `exp`. It does **not** check the `nonce`: the app does.
  - The issuer in the provider's discovery document must equal the configured one exactly (ASVS 10.5.3); go-oidc checks it.
  - The app also requires `aud` to be exactly its client ID, with no other audience.
  - The callback validates the `iss` parameter of the authorization response, which Google's discovery document says it returns.
  - Google may send the ID token issuer without `https://`, and go-oidc accepts it. The stored issuer is always the constant `https://accounts.google.com`.
  - Testing and production use separate Google Cloud projects, as Google's policy requires.
  - Scopes `openid email profile`; no refresh tokens are stored.
  - **Redirect state:**
    - `state`, `nonce`, the PKCE `code_verifier` and `return_to` live in a short-lived `__Host-oidc` cookie for the duration of the redirect.
      - Attributes: `Secure`, `HttpOnly`, `SameSite=Lax` (required so the cookie is sent on the cross-site top-level callback GET from Google), `Path=/`, `Max-Age=600`.
      - Content: one cookie per flow, AEAD-encrypted with a server key.
    - The callback rejects a missing, expired or mismatched cookie and deletes it in every outcome.
- **Email OTP (fallback):**
  - An 8-digit code, valid 10 minutes, single use.
  - Stored as HMAC-SHA256 with a server-side key (a secret from the environment) and compared in constant time.
  - **Bound to the request:** a short-lived `__Host-otp` cookie ties the code to the browser that asked for it.
  - A request that gets no code counts against no limit of the address.
  - A new request cancels only the earlier code of the same browser, so a stranger cannot cancel a member's code.
  - The address is rejected if it has unprintable characters. The code page repeats it, so that a typo is visible.
  - The email is sent after the response, so that the response time does not reveal whether an account exists.
  - **Who receives sign-in codes:** only addresses that already have an email identity, or a request that carries a pending `__Host-invite` cookie.
    - Every other request gets the same response and no email is sent.
    - Responses are uniform and do not reveal whether an account exists.
    - A verified address that belongs to a Google-only user creates no user and links nothing (see Identity).
  - **Send limits:**
    - per email and client IP: 3 per 15 min and 5 per 24 h;
    - per email: 20 per 24 h;
    - per client IP: 10 per hour and 20 per 24 h. An IPv6 client is its /64 prefix;
    - per invitation: 5 in its lifetime;
    - global: 100 sign-in codes per day, a circuit breaker that stops sending and logs an alert. This protects the SMTP reputation and quota. [Fresh-login](#fresh-login) codes are counted apart.
  - **Verification limit:** 5 attempts per code. There is no daily limit per address, which anyone could use up.
  - **Accepted risks (ASVS 6.1.1):** someone with 4 or more IP addresses can still use up an address's daily sends, and with 5 or more the global ones; a holder of an IPv6 prefix larger than /64 counts as many. Google login, open sessions and fresh login are not affected. An unused invitation lets its holder send at most 5 codes to addresses of their choice. Guesses against one address are bounded by 20 codes × 5 attempts a day, about 1 chance in 1,000,000 per day of attack, and the member receives the emails.
  - **Client IP behind Cloudflare Tunnel:**
    - The IP comes from `CF-Connecting-IP`, trusted only when the request arrives from the cloudflared connector: the app port is reachable only on the internal Docker network, where cloudflared is the sole ingress.
    - Otherwise the socket peer address is used and the header is ignored.
    - In the spike, Cloudflare itself rejected a request that carried a forged header (403, `error code: 1000`). The rule above stays.
  - The code is typed in the *same* browser context, so it works inside in-app browsers. Magic links are rejected because they open in a different browser and cookie jar.
- **In-app browser handling:**
  - Detect embedded webviews by the `; wv)` marker **and** by app names. The marker alone is not reliable (see the spike results).
  - Show an interstitial with "Open in browser" (Android `intent://` to the default browser; iOS instructions) and a link to copy, and offer the OTP path, which works in webviews. The button's link carries the invitation token, which the server recovers from `__Host-invite`.
  - **The Google button is hidden.** Google does not reliably block webviews, and the host app can observe what is typed into one, the Google password included. An undetected webview still shows the button.
  - Without a pending invitation, a member who signed up with Google and has no email identity gets no sign-in code: the interstitial tells them to open the browser.

### Authentication pathways
There are two, and no other way to get a session:

| Pathway | Proof | Controls |
|---|---|---|
| Google (OIDC) | A Google account | Code flow with PKCE, `state`, `nonce`; ID token validation |
| Email code | Access to the mailbox | Single use, 10 minutes, bound to the browser, send and attempt limits |

Both count as single-factor, and both obey the same signup policy and session rules.

### Fresh login
Sensitive actions need an **email code verified in the last 10 minutes**, whatever the pathway of the session.

- Google cannot be asked for it: it [does not support re-authentication requests](https://developers.google.com/identity/siwg/security-bundle.md.txt), and a new redirect may succeed silently. Its `auth_time` claim needs a published and verified app, and says when the user signed in to Google, not that they are present now.
- The code goes to the address of the user's email-code identity, or else to the one Google last returned with `email_verified=true`. It proves access to that mailbox; it opens no session and creates no identity. It counts as full re-authentication (ASVS 7.5.1).
- Only the session that verified the code is fresh.
- These codes follow the rules of sign-in codes, but have their own limits: 5 per session and 20 per user per 24 h, and 50 per day in all. Requests without a session use up none of them, and one stolen session cannot use up its owner's.

### Exception to ASVS 6.3.3
**Reviewed against ASVS 5.0.0 L2 with one documented exception**, for chapters V6, V7 and V10 ([review](../security/asvs-auth-review.md)).

**Requirement 6.3.3 (L2), official text:** "Verify that either a multi-factor authentication mechanism or a combination of single-factor authentication mechanisms, must be used in order to access the application. For L3, one of the factors must be a hardware-based authentication mechanism which provides compromise and impersonation resistance against phishing attacks while verifying the intent to authenticate by requiring a user-initiated action (such as a button press on a FIDO hardware key or a mobile phone). Relaxing any of the considerations in this requirement requires a fully documented rationale and a comprehensive set of mitigating controls." ([V6 Authentication](https://github.com/OWASP/ASVS/blob/v5.0.0/5.0/en/0x15-V6-Authentication.md))

**On documented exceptions:** "any attempt to relax these requirements should be accompanied by a clear plan on how the risks around authentication will be mitigated, taking into account NIST's guidance and research on the topic." (same page). The verifier "should also provide an opinion on the rationale of excluding the requirements which haven't been implemented." ([Assessment and Certification](https://github.com/OWASP/ASVS/blob/v5.0.0/5.0/en/0x04-Assessment_and_Certification.md))

- **Reason:** relatives sign in rarely, from WhatsApp, on their own phones. A mandatory second factor would lock some of them out. The app holds no payment data; the main harm of a takeover is reading a family's wish lists and claims.
- **Compensating controls:** invite-only signup; a single-use, 10-minute, rate-limited code bound to the requesting browser; no linking of identities by email alone; a [fresh login](#fresh-login) before changing identities or for admin actions; server-side sessions that the user and an admin can revoke. Google accounts may have multi-factor authentication, but the app does not verify it, so it is not counted.
- **Revisit when:** passkeys are added; the app stores payment data or other sensitive data; it opens beyond invited families; or an account takeover occurs.

### Sessions
- Server-side sessions in PostgreSQL. The cookie holds an opaque 256-bit ID; only its hash is stored.
- Cookie: `__Host-session`, `Secure`, `HttpOnly`, `SameSite=Lax`, `Path=/`. `Strict` would drop the cookie on arrival from WhatsApp links.
- Rotate the session ID on login, on a fresh login and on privilege change. Idle timeout 30 days, absolute 90 days; logout and "sign out everywhere" revoke server-side.
- **Session lifetime:** NIST SP 800-63B-4 says that the overall timeout [SHOULD be no more than 30 days at AAL1](https://pages.nist.gov/800-63-4/sp800-63b/aal/), the level of a single-factor login. The absolute 90 days deviate from it: relatives use the app in seasons, and a monthly login would be friction for low-sensitivity data. Sessions are revocable by the user and by an admin, and identity changes need a fresh login.
- **Session limit:** 10 per user; a new login beyond it ends the least recently used one.
- **Session control:**
  - Disabling or deleting a user ends their sessions.
  - Users see their sessions and can end any of them, after a fresh login. A family admin can end the sessions of a member of their family, which also signs that person out of their other families. Ending the sessions of any user, or all sessions, is an operator command, like the first-admin bootstrap (ASVS 7.4.5).
  - Linking or unlinking an identity needs a fresh login and offers to end the other sessions.
  - Every authenticated page shows the logout control.
  - Admin actions need a fresh login.
- **Relation to the Google session:** they are independent. Signing out of the app does not sign out of Google, and ending the Google session does not end the app session; the timeouts above bound it.
- **CSRF:**
  - Connect unary calls are `POST` with `application/json` or `application/proto`, so browsers send a CORS preflight; no CORS is allowed.
  - Additionally enforce an `Origin` / `Sec-Fetch-Site` check on all mutations. The standard library's `http.CrossOriginProtection` does it; it lets through a request with neither header, and the auth spec decides whether that stays.
  - Pages with forms use `Referrer-Policy: same-origin`, except the invite page, whose URL carries the token (see Invitations). With `no-referrer`, browsers send `Origin: null` on form posts.
- Responses carrying personal data set `Cache-Control: private, no-store` (see ADR-004).

### Test strategy
- **Unit:** table-driven tests of authorization policies, invitation lifecycle, OTP limits and the identity-linking rules.
- **Integration:**
  - `navikt/mock-oauth2-server` 6.1.5 (2026-11-09) runs in testcontainers-go and exercises the real OIDC code path (discovery, JWKS, PKCE, nonce, error cases). Not 7.0.0 (2026-11-14) or 8.0.0 (2026-12-07): both majors are less than three months old ([ADR-002](002-technology-stack.md), version policy).
  - A fake SMTP sink captures OTP codes.
- **E2E:** Playwright against the mock IdP. There is no production login backdoor; test-only configuration lives in the test profile.
- **Manual:** a device matrix of Android and iOS × WhatsApp in-app browser on/off × Google and OTP. The spike ran the rows available on two phones (see [Spike results](#spike-results)); the auth spec tests the rest.

## Consequences
- **Positive:**
  - A login flow that is fully reviewable in the repo and testable without Google.
  - Robust behavior from WhatsApp, with a webview-safe fallback.
  - A clean separation between identity and family authorization.
- **Negative / trade-offs:**
  - In-house ownership of security-critical code.
  - An SMTP provider dependency plus DNS work for SPF/DKIM/DMARC.
  - Long-lived sessions trade some security for UX on shared family devices (mitigated by revocation and per-device session listing).
  - An admin sends one invitation link per person, not one to the family chat.
  - In a webview, members who use Google must move to the browser.
- **Follow-ups:**
  - Auth spec: the rows of the [review](../security/asvs-auth-review.md) marked Spike, Design or Added become acceptance criteria.
  - Test the rows of the device matrix that the spike did not verify.
  - Auth spec: settle four gaps that the last review left open:
    - "One address, one user" blocks user creation only. Adding or linking an identity, or a changed Google email, can still put one address on two users.
    - The code that adds an email-code identity has no recipient rule or send limit.
    - The order between the address rules and the "you need an invitation" page, and between linking and "ask the operator", is not stated.
    - Account recovery covers a lost Google account, not a lost mailbox.
  - Choose the transactional email provider (minor; justify in the commit body).
  - Google Cloud OAuth client with production redirect URIs on the subdomain.
  - Passkeys reconsidered later.
  - Publish the Google OAuth app to production status to remove the testing warning shown to users. Showing the app's name and logo also needs Google's [brand verification](https://support.google.com/cloud/answer/15549049).

## Spike results
Run on 2026-12-23. The code is on the `spike/auth` branch and is never merged.

**Automated:** the OIDC, invitation, code and session tests passed, with an in-process fake provider. A separate test against `mock-oauth2-server` 6.1.5 signed in and joined, rejected a foreign nonce and showed that the server enforces PKCE.

**Through a Cloudflare Tunnel:** cross-origin posts got 403; a forged `CF-Connecting-IP` never reached the app.

**Devices** (WhatsApp 2.26.49.97 and Chrome 159 on Android 16; WhatsApp 2.26.49.75 on iOS 27.2.1):

| Context | Opened in | Google | Email code | Session kept |
|---|---|---|---|---|
| Android, WhatsApp, default settings | Chrome | Pass | Pass | Pass |
| Android, WhatsApp in-app browser | No such setting in this version | — | — | — |
| Android, Instagram webview (stand-in for a webview) | Webview | Pass, not blocked | Pass | Pass |
| iPhone, WhatsApp | Chrome, that phone's default browser | Pass | Not tried | Pass |
| iPhone, WhatsApp in-app browser | Not available | — | — | — |

**Findings:**
- **Google did not block the Instagram webview.** The request that started the login had the `; wv)` marker; the callback and later requests did not. Inferred: Instagram removes it.
- **"Open in browser":** the interstitial's button keeps the invitation. The webview's own menu opens `/`, without the token, because the page had removed it from the address bar; a browser without the cookie loses the invitation (inferred from the server log).
- **Third parties fetch invitation links.** Link previews consumed nothing. After a link was sent by Instagram, clients that appear to be Meta's also fetched it, one of them running the page's script.

**Not verified:** Safari; on iOS, the email code, an in-app browser and the interstitial; a reload of the code page on a phone; the hidden Google button and the token kept in the address bar, both decided after the spike.

## Decisions on the spike
Taken by the author on 2026-12-23.

1. Invitations are single use, one per person (ASVS 6.4.1).
2. Send limits are per email and client IP, with a higher ceiling per email, and there is no daily verification limit (ASVS 6.1.1). The remaining risk is accepted.
3. The unnumbered sentence of ASVS V6.6 against email does not count as a second exception.
4. The Google button is hidden in embedded webviews.
5. The invitation token stays in the address bar in embedded webviews.
6. The iOS rows that the spike did not verify are accepted as such; the auth spec tests them.
7. This ADR is Accepted.
8. Email codes have 8 digits, not 6: without the daily verification limit, 6 digits would give an attacker who persists for a year about a 3.6% chance against one address; 8 digits, under 0.05% (about 0.2% against some address, at the global limit). The spike used 6.
9. For ASVS 7.5.1, an email code counts as full re-authentication, also for members who sign in with Google. Google cannot be asked to re-authenticate them.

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

**Added with the spike (accessed 2026-12-23):**
- OWASP ASVS 5.0.0: https://github.com/OWASP/ASVS/tree/v5.0.0/5.0/en
- NIST SP 800-63B-4, authentication assurance levels: https://pages.nist.gov/800-63-4/sp800-63b/aal/
- Google OAuth 2.0 policies (separate projects): https://developers.google.com/identity/protocols/oauth2/policies
- Google discovery document: https://accounts.google.com/.well-known/openid-configuration
- Google OAuth app branding: https://support.google.com/cloud/answer/15549049
- Google ID token claims and `prompt` values: https://developers.google.com/identity/openid-connect/reference
- Google session age claims and re-authentication: https://developers.google.com/identity/siwg/security-bundle.md.txt
