# Dayguild Accounts

This Python component implements the Accounts side of [Dayguild’s browser sign-in protocol](../internal/guild/oauth.go). Dayguild remains the identity authority. An operator supplies the account directory, verified sessions and sign-in pages. No connection to a hosted memory service is required.

## Run the contract tests

With uv installed, run the following from the repository root.

```sh
./accounts/test.sh
```

The script uses Python 3.12 and the dependencies pinned in `accounts/uv.lock` in a fresh temporary environment. After caching Python and dependencies, use `UV_OFFLINE=1 ./accounts/test.sh` to run offline. Tests use synthetic identities and an in-process HTTPS client. They exercise login, signup handoff, single-use redemption, logout, origin checks, mismatched and expired flows, capacity limits and concurrent consumption. They require no live account.

## Runtime limits

Run one process with one shared `Authority` instance. The adapter keeps up to 4,096 pending flows and codes in memory under a lock. It checks expiry on access and reclaims expired entries when full. At capacity, new requests receive HTTP 503. Restarting clears all pending flows and codes, so users must start sign-in again. Multiple workers or replicas cannot share this state.

The adapter writes no session secrets to disk. Configure your identity service and proxy to keep cookies, codes and callback query strings out of logs. Session persistence and revocation belong to the identity service.

## Connect an existing identity service

Install the runtime dependencies with `uv sync --project accounts --locked --no-dev`. Load `dayguild_accounts.py` in your identity service. Instantiate `Authority(guild_origin, accounts_origin, identity, revoke)` and serve the ASGI router returned by `authority.routes(page, headers)` at the Accounts origin. Configure the Go application with matching `DAYGUILD_ORIGIN` and `DAYGUILD_ACCOUNTS_ORIGIN`. Use distinct canonical HTTPS origins on the same site, without trailing slashes, so strict cookies work for logout.

- Provide request size limits, rate limiting, trusted host validation and TLS at the server boundary.
- The identity service handles enrollment, email verification, factors, recovery and session expiry. Set an unpredictable opaque `__Host-dayguild-account` cookie with Secure, HttpOnly, SameSite=Strict, Path=/ and no Domain. Rotate it when the session changes.
- Both synchronous callbacks take the lowercase hex SHA-256 digest of the cookie value. `identity` returns `None` for any missing, unverified, expired or revoked session. Otherwise it returns a tuple of stable subject (32 URL-safe letters, digits, underscores or hyphens), display name (1–120 UTF-8 bytes) and verified email (up to 254 bytes). `revoke` invalidates that session.
- Supply a trusted HTML template containing `<title>Dayguild Accounts</title>` and `<body data-authority>`. Supply headers including a content security policy that restricts scripts, form actions and framing. The router inserts the flow identifier and mode as body attributes. Keep the identity provider’s other routes separate from the four routes below.

## HTTP contract

1. Dayguild redirects to `GET /dayguild/authorize` with `mode` (login or signup), `state` and an S256 `code_challenge`. The router sets a browser-bound flow cookie for 15 minutes.
2. After authentication and user approval, the Accounts page posts JSON `{"action":"dayguild-confirm","guild":"<data-guild value>"}` to `/account` from the exact Accounts origin. Provide `workspace_tag(request)` to the authenticated page through a same-origin, uncached response and send it as `X-Workspace-Session`. Keep the session cookie HttpOnly. Navigate to the returned `redirect`, which points to Dayguild’s fixed `/guild/callback` with code and state.
3. Dayguild posts JSON containing `code` and `code_verifier` to `/dayguild/exchange`. The router consumes the code, checks the verifier and rechecks the verified session. The response contains `sub`, `name` and `email`. Codes expire after 60 seconds.
4. A browser form from the Dayguild origin posts to `/dayguild/logout`. The router revokes the session, clears both cookies and redirects to Dayguild.

See [the test adapter](test_accounts.py) for an in-process example. Its synthetic session directory and HTML fixture are test-only.
