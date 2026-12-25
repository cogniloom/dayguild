# Deploying the Guild gateway

The [local stack](local.md) runs a single project board. For multiple private Guilds, build the same application image and configure it with the following settings. Use separate HTTPS origins for the app and Accounts, persistent private storage, and a TLS proxy that supports long polling. The public repository supplies the [Accounts protocol adapter](../accounts/README.md). Operators provide the identity directory, sign-in pages, recovery flows and delivery credentials.

| Setting | Purpose |
| --- | --- |
| `DAYGUILD_ORIGIN` | Canonical app origin, such as `https://app.example.org`. Enables the Guild gateway. |
| `DAYGUILD_ACCOUNTS_ORIGIN` | Dedicated Accounts origin, such as `https://accounts.example.org`. |
| `DAYGUILD_MASTER_KEY_FILE` | Read-only file holding a randomly generated 32-byte key as 64 hex characters. Back up separately and keep the original key on restart. |
| `STRATA_DATA_DIR` | Persistent writable directory for the service user. The Docker image defaults to `/data`. |
| `DAYGUILD_MAX_OPEN` | Maximum number of open Guild stores. Defaults to 24. |
| `DAYGUILD_BETA_PORTFOLIOS`, `DAYGUILD_BETA_PROJECTS`, `DAYGUILD_BETA_GUESTS` | Plan limits. The defaults are 1, 5 and 3. |
| `DAYGUILD_TRUSTED_PROXY` | Optional CIDR for the proxy that supplies verified client addresses. |
| `DAYGUILD_INSIGHTS_SOCKET` | Optional absolute path for a private read-only operator socket. Omit to disable product activity collection. |
| `REMBERO_ORIGIN` | Optional memory provider. Leave empty unless the service also recognizes your issuer. |
| `DAYGUILD_HOST_TOKEN_FILE` | Optional shared credential for the [hosted API-key pool](../cmd/dayguild-host/README.md). |
| `PUSH_URL`, `PUSH_TOKEN_FILE`, `PUSH_PUBLIC_KEY_FILE` | Optional [private push relay](../push/README.md). |

Run the server as an unprivileged user. Mount keys read-only and restrict the service to its data directory. Keep request bodies, authorization headers and OAuth query strings out of proxy logs. Keep each environment on its own origins, keys, volumes and runner profiles. Start with a synthetic identity and check sign-in, signup, logout, access isolation and worker revocation before inviting users.

## Optional memory

Dayguild is the OAuth authority and Rembero is the client. The hosted app uses `https://rembero.com` and a single registered callback at `https://rembero.com/dayguild/callback`. An independent installation needs a corresponding client configured for its own issuer.

A user can skip the invitation or authorize identity access. Existing Rembero users can choose **Settings → Link Dayguild** after signing in there. Both accounts must have the same verified email. Authorizing an account and sharing a note are separate decisions. The app displays the selected revision before sharing it with the member’s agents. Updates in Rembero require a new selection.

## Optional operator reports

The reports span Guilds and include account names, email addresses, project names and task status. Keep the socket in a dedicated directory owned by the service user with mode `0700`. Dayguild creates a Unix socket with mode `0600`. Only share that directory with a trusted operator service running under the same numeric user ID. Never publish it through the public HTTP proxy. Require a separate operator identity, a second factor and an audit log for each report.

The operator service can read `GET /insights` over the socket. The snapshot includes up to 2,000 users, 3,000 projects and the latest 500 unarchived tasks. Check the returned scope for missing or truncated data. Task totals count unarchived tasks in active projects. Completed tasks have a status in the done category.

The gateway keeps up to 100,000 events for 24 hours in the encrypted registry. Each event records an allowed action, available account and project IDs, time, status and duration. It excludes prompts, task bodies and request parameters. For a single account, request `GET /activity?user=ACCOUNT_ID&before=0`. Omit `user` for all accounts. Repeat with the returned `next` value as `before` until it is zero. Each response contains up to 500 entries. A full queue can drop events, so the activity log is unsuitable for billing.

Resource history starts when collection is enabled. Samples arrive every minute. On Linux, CPU and memory use container limits where available. Disk usage measures the filesystem holding the data directory. CPU needs two samples. Missing values indicate unavailable measurements.
