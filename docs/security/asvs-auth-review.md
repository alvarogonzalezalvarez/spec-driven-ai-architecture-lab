# ASVS review of the authentication design

- **Reviewed:** the design of [ADR-003](../adr/003-authentication-and-sessions.md), with evidence from its spike (2026-12-23).
- **Standard:** OWASP ASVS 5.0.0, levels 1 and 2, chapters [V6 Authentication](https://github.com/OWASP/ASVS/blob/v5.0.0/5.0/en/0x15-V6-Authentication.md), [V7 Session Management](https://github.com/OWASP/ASVS/blob/v5.0.0/5.0/en/0x16-V7-Session-Management.md) and [V10 OAuth and OIDC](https://github.com/OWASP/ASVS/blob/v5.0.0/5.0/en/0x19-V10-OAuth-and-OIDC.md).
- **Not reviewed:** every other chapter, including those on browser security and cookies, cryptography, configuration, data protection and logging.
- **Result:** **reviewed against L2 with one documented exception**, [6.3.3](../adr/003-authentication-and-sessions.md#exception-to-asvs-633), for the three chapters above. It is a review of the design: most of it is not implemented.

This is not a compliance claim. The [decisions](../adr/003-authentication-and-sessions.md#decisions-on-the-spike) behind the result were taken by the author.

## How to read the status

| Status | Meaning |
|---|---|
| Spike | The spike showed it, with a test or an observation. The product code must show it again. |
| Design | ADR-003 requires it. Nothing implements or tests it yet. |
| Added | A rule added to ADR-003 by this review. Nothing implements or tests it yet. |
| N/A | The feature it covers does not exist here. |
| Exception | Not met, on purpose and documented. |

Every "Spike", "Design" and "Added" row becomes an acceptance criterion of the auth spec.

## V6 Authentication

| Req. | L | Subject | Status | Evidence or reason |
|---|---|---|---|---|
| 6.1.1 | 1 | Rate limits documented, no malicious lockout | Added | One source can use up neither an address's daily sends nor the global limit. Four or five IP addresses can, a risk the author accepted; a stricter verifier could count this as not met. |
| 6.1.2 | 2 | List of context-specific words | N/A | No passwords. |
| 6.1.3 | 2 | All pathways documented with their controls | Added | ADR-003, "Authentication pathways". |
| 6.2.1–6.2.12 | 1–2 | Password security | N/A | No passwords. |
| 6.3.1 | 1 | Brute-force controls implemented as documented | Added | The spike tested 5 attempts per code (`TestOTPRejected/too_many_attempts`). The send limits changed after it and are not tested. |
| 6.3.2 | 1 | No default accounts | Design | The first admin is bootstrapped explicitly. |
| 6.3.3 | 2 | Multi-factor authentication | **Exception** | See ADR-003. |
| 6.3.4 | 2 | No undocumented pathways, consistent controls | Added | ADR-003, "Authentication pathways". |
| 6.4.1 | 1 | Activation codes are random and expire soon or on first use | Added | An invitation is random and single use. The spike allowed several uses. |
| 6.4.2 | 1 | No password hints or secret questions | Design | None exist. |
| 6.4.3 | 2 | Secure password reset | N/A | No passwords. |
| 6.4.4 | 2 | Lost multi-factor factor | N/A | No multi-factor (see 6.3.3). |
| 6.5.1 | 2 | Codes usable only once | Spike | `TestOTPRejected/reused`. |
| 6.5.2 | 2 | Storage of lookup secrets | N/A | The text covers lookup secrets; there are none. Email codes are stored as a keyed HMAC. |
| 6.5.3 | 2 | Codes from a CSPRNG | Spike | `crypto/rand`. |
| 6.5.4 | 2 | At least 20 bits of entropy | Added | 8 random digits; the requirement gives 6 as sufficient. The spike used 6. |
| 6.5.5 | 2 | Defined lifetime, at most 10 minutes | Spike | `TestOTPRejected/expired`. |
| 6.6.1 | 2 | Codes over the phone network | N/A | None. |
| 6.6.2 | 2 | Code bound to the request that created it | Spike | `TestOTPRejected/other_browser`. Now written in ADR-003. |
| 6.6.3 | 2 | Rate limit against guessing | Spike | 5 attempts per code, tested. |
| 6.8.1 | 2 | No spoofing across identity providers | Design | Key is `(issuer, subject)`. |
| 6.8.2 | 2 | Signatures on assertions always validated | Spike | `TestCallbackRejects/wrong_signature`. |
| 6.8.3 | 2 | SAML assertions used once | N/A | No SAML. |
| 6.8.4 | 2 | Required strength and recentness checked | Added | Sensitive actions need recent authentication. Google cannot provide it, so the documented fallback is the app's own email code (ADR-003, "Fresh login"). A Google login counts as single-factor. |

**Not numbered, but relevant:** the introduction of V6.6 says "Unsafe out-of-band authentication mechanisms such as e-mail and VOIP are not permitted." The numbered requirement that bans email (6.3.6) is level 3, so this review does not count it as a second exception. The author confirmed that reading.

## V7 Session Management

| Req. | L | Subject | Status | Evidence or reason |
|---|---|---|---|---|
| 7.1.1 | 2 | Timeouts documented, deviations from NIST justified | Added | ADR-003, "Session lifetime". |
| 7.1.2 | 2 | Limit of parallel sessions | Added | 10 per user. |
| 7.1.3 | 2 | Federated session coordination documented | Added | ADR-003, "Relation to the Google session". |
| 7.2.1 | 1 | Tokens verified by the backend | Spike | Server-side lookup. |
| 7.2.2 | 1 | Dynamically generated tokens | Spike | Reference tokens. |
| 7.2.3 | 1 | CSPRNG, at least 128 bits | Spike | 256 bits or more. |
| 7.2.4 | 1 | New token on authentication, old one ended | Added | The spike did it on login (`TestInviteAndSession`). Re-authentication is new. |
| 7.3.1 | 2 | Inactivity timeout | Spike | `TestSessionExpiry`. |
| 7.3.2 | 2 | Absolute lifetime | Design | Implemented in the spike, not tested. |
| 7.4.1 | 1 | Ended sessions unusable | Spike | `TestInviteAndSession`. |
| 7.4.2 | 1 | Sessions end when an account is disabled or deleted | Added | |
| 7.4.3 | 2 | Option to end other sessions after a factor changes | Added | |
| 7.4.4 | 2 | Visible logout on authenticated pages | Added | |
| 7.4.5 | 2 | Admins can end sessions | Added | Family admins for their members; an operator command for anyone. |
| 7.5.1 | 2 | Re-authentication before changing sign-in attributes | Added | ADR-003, "Fresh login": an email code. |
| 7.5.2 | 2 | Users list and end their sessions | Added | |
| 7.6.1 | 2 | Lifetimes between relying party and provider behave as documented | Added | ADR-003, "Relation to the Google session". |
| 7.6.2 | 2 | A session needs an explicit user action | Spike | Both logins start from a form or a button. |

**Reading of 7.5.1:** the requirement asks for full re-authentication. A member who signs in with Google proves their mailbox instead, because Google cannot be asked to re-authenticate. The author decided that this counts.

## V10 OAuth and OIDC

The app is an OAuth client and OIDC relying party. Google is the authorization server and OpenID provider.

| Req. | L | Subject | Status | Evidence or reason |
|---|---|---|---|---|
| 10.1.1 | 2 | Tokens only where needed | Spike | Tokens stay in the backend and are not stored. |
| 10.1.2 | 2 | Response bound to the user agent and transaction | Spike | `TestCallbackRejects` (state, nonce, verifier, cookie). |
| 10.2.1 | 2 | CSRF protection of the code flow | Spike | State and PKCE S256. |
| 10.2.2 | 2 | Mix-up defence | N/A | One authorization server. `iss` is validated anyway. |
| 10.3.1–10.3.4 | 2 | Resource server | N/A | The app accepts no access tokens. |
| 10.4.1–10.4.11 | 1–2 | Authorization server | N/A | Operated by Google. The client is confidential, uses PKCE S256, asks only for `openid email profile` and will register one exact redirect URI. |
| 10.5.1 | 2 | ID token replay (nonce) | Spike | `TestCallbackRejects/wrong_nonce`. go-oidc does not check it; the app does. |
| 10.5.2 | 2 | User identified by `sub` | Spike | Key is issuer and `sub`. |
| 10.5.3 | 2 | Provider metadata issuer matches exactly | Added | go-oidc `NewProvider` rejects a mismatch (read in its source, not tested here). |
| 10.5.4 | 2 | `aud` equal to the client ID | Added | go-oidc only checks that `aud` contains it, and so does the spike. |
| 10.5.5 | 2 | Back-channel logout | N/A | Not used. |
| 10.6.1–10.6.2 | 2 | OpenID provider | N/A | Google. |
| 10.7.1–10.7.3 | 2 | Consent management | N/A | Google. |
