# Dayguild Accounts

This Python component implements the Accounts side of [Dayguild’s browser sign-in protocol](../internal/guild/oauth.go). Dayguild remains the identity authority. An operator supplies the account directory, verified sessions and sign-in pages. No connection to a hosted memory service is required.

## Run the contract tests

On Linux with uv, curl, tar and sha256sum, run this from the repository root.

```sh
./accounts/test.sh
```

The script verifies the archive of [public pairing library revision 2f74bfa](https://github.com/cogniloom/loomledger/tree/2f74bfa87adb64c349ca860ba2d9118928facda2) against a pinned SHA-256 digest. It uses Python 3.12 and that revision’s locked dependencies in a temporary environment. The component imports only the public pairing helpers for short-lived SQLite records, digests and response headers. The [upstream Apache-2.0 license](https://github.com/cogniloom/loomledger/blob/2f74bfa87adb64c349ca860ba2d9118928facda2/LICENSE) remains in the extracted tree.

For offline runs, set `LOOMLEDGER_ARCHIVE` to an absolute path to the same GitHub tarball and `UV_OFFLINE=1` after caching Python and the dependencies. The tests use temporary storage, synthetic identities and an in-process HTTPS client. They exercise login, signup handoff, single-use redemption and logout before redemption. They send no email and require no live account.

## Connect an existing identity service

Load `dayguild_accounts.py` alongside the pinned public package. Instantiate `Authority(directory, guild_origin, accounts_origin, identity, revoke)` and serve the ASGI router returned by `authority.routes(page, headers)` at the Accounts origin. Configure the Go application with matching `DAYGUILD_ORIGIN` and `DAYGUILD_ACCOUNTS_ORIGIN`. Use distinct canonical HTTPS origins on the same site, without trailing slashes, so strict cookies work for logout.

- Give the router a private, writable directory for its own `pairing.db`. All instances handling one flow must share that database with SQLite locking. Provide request size limits, rate limiting, trusted host validation and TLS at the server boundary.
- The identity service handles enrollment, email verification, factors, recovery and session expiry. Set an unpredictable opaque `__Host-dayguild-account` cookie with Secure, HttpOnly, SameSite=Strict, Path=/ and no Domain. Rotate it when the session changes.
- Both synchronous callbacks take the lowercase hex SHA-256 digest of the cookie value. `identity` returns `None` for any missing, unverified, expired or revoked session. Otherwise it returns a tuple of stable subject (32 URL-safe letters, digits, underscores or hyphens), display name (1–120 UTF-8 bytes) and verified email (up to 254 bytes). `revoke` invalidates that session. Use a separate store for callbacks since redemption holds a transaction on the flow database.
- Supply a trusted HTML template containing `<title>Dayguild Accounts</title>` and `<body data-authority>`. Supply headers including a content security policy that restricts scripts, form actions and framing. The router inserts the flow identifier and mode as body attributes. Keep the identity provider’s other routes separate from the four routes below.

## HTTP contract

1. Dayguild redirects to `GET /dayguild/authorize` with `mode` (login or signup), `state` and an S256 `code_challenge`. The router sets a browser-bound flow cookie for 15 minutes.
2. After authentication and user approval, the Accounts page posts JSON `{"action":"dayguild-confirm","guild":"<data-guild value>"}` to `/account` from the exact Accounts origin. Provide `workspace_tag(request)` to the authenticated page through a same-origin, uncached response and send it as `X-Workspace-Session`. Keep the session cookie HttpOnly. Navigate to the returned `redirect`, which points to Dayguild’s fixed `/guild/callback` with code and state.
3. Dayguild posts JSON containing `code` and `code_verifier` to `/dayguild/exchange`. The router consumes the code, checks the verifier and rechecks the verified session. The response contains `sub`, `name` and `email`. Codes expire after 60 seconds.
4. A browser form from the Dayguild origin posts to `/dayguild/logout`. The router revokes the session, clears both cookies and redirects to Dayguild.

See [the test adapter](test_accounts.py) for an in-process example. Its synthetic session directory and HTML fixture are test-only.
