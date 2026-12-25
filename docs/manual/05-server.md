# Server operations

## Run the standalone board

**Requirements** · Git, Bash, Docker with Compose v2 and `up --wait` support. Use a private checkout on Linux, macOS or WSL with host port 7080 free. Allow downloads for the initial image, OS packages and TypeScript build.

```bash
git clone https://github.com/cogniloom/dayguild.git
cd dayguild
git checkout ba3ab9233d8cd16a4764d9943c0d72adcbecfd2a
bash scripts/up.sh
docker compose ps
curl -fsS http://localhost:7080/healthz
```

Verify that `app` is healthy and the response includes `"status":"ok"`. On an empty board the revision can be 1. Use **http://localhost:7080** exactly in your browser. The configured browser origin matters.

![Local administrator sign-in form before entering a password](figures/figure-local-login.png)

*Figure 15. Local sign-in uses admin@localhost.test. The quickstart creates the initial password in the checkout’s private .env file.*

Read `STRATA_ADMIN_PASSWORD` locally. An existing `.env` is reused. Changing the password variable does not reset an existing account. Create a test project and verify a saved item after refreshing.

This stack serves a single local board over loopback HTTP. Keep that binding. Hosted Accounts, Dawn, Guild switching, subscriptions and the Connect queue require the gateway deployment. Run `docker compose down` to stop without dropping the volume. Re-run `bash scripts/up.sh` to start.

## Back up the local volume

Use these commands only for the standalone Compose board. Place the checkout and backup on private encrypted storage. The procedure stops writes and streams a complete tar archive from a temporary container using the same volume. Schedule downtime.

### Record the recovery set

| Material | Purpose |
| --- | --- |
| Source commit and Compose files | Rebuild the same application and volume layout. |
| Named data volume | Encrypted databases and supporting files. |
| Original `.env` stored separately | Admin initialization and three independent 64-hexadecimal-character keys. |

`STRATA_DB_KEY` opens strata.db. `STRATA_GITHUB_DB_KEY` opens github.db. `STRATA_INTEGRATION_KEY` protects integration credentials. Store a separate protected copy of the original configuration before proceeding. Replacing a key cannot recover data.

### Capture with Bash

From the checkout root choose an unused archive path. Confirm there is space and all edits are finished.

```bash
umask 077
backup="../dayguild-$(date -u +%Y%m%dT%H%M%SZ).tar"
git rev-parse HEAD
docker compose volumes
docker compose stop app
docker compose ps --all
```

Confirm the app is stopped. Run the following in the same shell.

```bash
( set -C
  docker compose run --rm --no-deps -T --entrypoint tar app \
    -C /data -cpf - . > "$backup"
) && tar -tf "$backup" | grep -Fx './strata.db'
docker compose start app
docker compose ps
```

Check the archive command succeeded and `./strata.db` appeared. Wait until healthy. If the archive command failed, mark the copy incomplete and repeat the procedure. Record an independent SHA-256 digest and test restoring the archive. Keep the encryption keys outside the archive.

## Restore onto an empty volume

**Precondition** · Isolated recovery host with Docker, the recorded source revision and Compose configuration. Restore the original protected `.env` to this checkout before the first start. Confirm the archive checksum using the saved digest. Use only a trusted archive you created.

### Restore with Bash

Substitute the real archive path. Use a new Compose project name. Run the following in a fresh shell on the **recovery machine** with no services using the target volume or port 7080.

```bash
set -eu
export COMPOSE_PROJECT_NAME=dayguild-restore-check
backup=../dayguild-restore.tar
test -r "$backup"
test -r .env
tar -tf "$backup" | grep -Fx './strata.db'
docker compose build app
docker compose run --rm --no-deps -T --entrypoint sh app -ec '
  test -z "$(ls -A /data)" || exit 1
  tar -C /data -xpf -
' < "$backup"
docker compose up -d --wait
curl -fsS http://localhost:7080/healthz
```

The guard exits before extraction if `/data` contains anything. If it trips, verify the project and volume selection. Do not clear the directory. Use a fresh destination. If extraction fails halfway through, retain that volume for diagnosis and restart on another empty volume.

### Decide whether the restore passed

- Sign in with an **existing** account and check the recorded project and task titles. Seeing a new empty workspace is a failed recovery.
- Compare a known attachment, status, due date and access rules where applicable. Verify that restarting the service preserves the same data.
- Keep the original installation unchanged until the recovery checks pass. Record elapsed recovery time, the source revision, backup time and result.

The encrypted quickstart has no built-in SQLite restore command. A plaintext legacy volume needs a separate migration plan.

## Validate a recovered project

The reference rehearsal used a disposable Compose deployment, one project and three open tasks. The source was stopped before the archive was taken. The restored app used a new volume and the same keys.

![Workspace overview of the Launch pilot project after restoring three tasks](figures/figure-restored.png)

*Figure 16. The restored overview should show one project, three work items and zero completed items for this fixture.*

| Checkpoint | Expected result for the fixture |
| --- | --- |
| `GET /healthz` | Status ok, revision 5 |
| Original login | Existing administrator reaches the workspace |
| Workspace bases | Launch pilot |
| Work item 1 | Verify two recovery checks |
| Work item 2 | Prepare rollout checklist |
| Work item 3 | Confirm pilot group |

Real deployment counts and revision numbers will differ. Before your own backup, record non-sensitive identifiers and representative counts. Confirm a known record can be opened. A green health check by itself proves only that the service responds.

After verification stop an isolated rehearsal with `docker compose down` in the same project context. This retains its volume. Dispose of test data under your retention procedure.

## Configure the Guild gateway

Use a distinct deployment for a hosted service. The standalone Compose file has no production identity backend. The following variables configure the `cmd/strata` binary in Guild mode. Set them in the **app service environment**. The server reads them on startup.

| Setting | Contract |
| --- | --- |
| `DAYGUILD_ORIGIN` | Canonical app origin, for example `https://app.example.org`. A nonempty value selects the Guild gateway. |
| `DAYGUILD_ACCOUNTS_ORIGIN` | Separate identity origin, for example `https://accounts.example.org`. |
| `DAYGUILD_MASTER_KEY_FILE` | Read-only path to a protected 32-byte random key encoded as 64 hex characters. Back up the original independently. |
| `STRATA_DATA_DIR` | Private, persistent, writable directory. The image sets `/data`. The binary default is `./data`. |
| `STRATA_LISTEN` | Binary default `127.0.0.1:7080`. The image listens on port 7080 inside the container. Restrict exposure to the TLS proxy. |
| `DAYGUILD_TRUSTED_PROXY` | Optional single CIDR for the proxy that overwrites `X-Real-IP`. Omit for direct clients. |
| `DAYGUILD_DOWNLOADS` | Optional bundle directory for authenticated downloads. Mount read-only. |
| `DAYGUILD_MAX_OPEN` | Default 24 simultaneously open Guild stores. |
| `DAYGUILD_BETA_PORTFOLIOS` | Default 1 portfolio per Guild. |
| `DAYGUILD_BETA_PROJECTS` | Default 5 projects per Guild. |
| `DAYGUILD_BETA_GUESTS` | Default 3 guests per Guild. |

The four numeric settings accept integers from 1 through 256. Invalid values stop startup. The gateway opens `registry.db` and `<guild-id>.db` under its data directory with separately derived keys. Preserve the entire directory and matching master key. The standalone board’s three-key recovery procedure does not restore this deployment.

## Identity and optional services

Run the app and Accounts on distinct HTTPS origins. The public [Accounts adapter](https://github.com/cogniloom/dayguild/tree/ba3ab92/accounts) supplies the protocol. Operators provide the directory, authentication pages, enrollment, recovery and verified sessions. Use a single shared Authority instance. Pending flows live in process memory.

### Account exchange

1. App redirects the browser to `GET /dayguild/authorize` with mode, state and an S256 challenge. The Accounts flow cookie is browser-bound and lasts 15 minutes.
2. After authentication and approval, Accounts returns a single-use code to the registered callback. The app posts the code and verifier to `/dayguild/exchange`.
3. Accounts checks the verifier and current session. A code expires after 60 seconds. A successful response includes subject, name and email. `POST /dayguild/logout` handles account sign-out.
4. Verify signup, login and logout with synthetic accounts. Restarting Accounts invalidates pending exchanges. Begin a fresh flow if necessary.

### Optional configuration

| Setting | Role |
| --- | --- |
| `REMBERO_ORIGIN` | Optional memory client. Explicit empty disables it. Register the issuer and exact callback before enabling. |
| `DAYGUILD_HOST_TOKEN_FILE` | Shared credential file for the separately deployed API-key execution pool. |
| `PUSH_URL` and `PUSH_TOKEN_FILE` | Private notification relay address and credential. A configured URL needs a token. |
| `PUSH_PUBLIC_KEY_FILE` | Public subscription key file, overrides `PUSH_PUBLIC_KEY`. |
| `STRATA_SMTP_ADDR` and `STRATA_SMTP_FROM` | Mail relay endpoint and sender. Omitting the address disables the SMTP sender. |
| `STRATA_SMTP_USER`, `STRATA_SMTP_PASSWORD_FILE` and `STRATA_SMTP_TLS` | Relay login, protected password file and transport mode. Default mode is `starttls`. |

**Rollout check** · Use two isolated Guilds to verify sign-in, membership visibility, invitations and worker revocation. Keep credentials, authorization query strings and request bodies out of logs. Test optional delivery separately with synthetic data.
