# Run Dayguild locally

Install Docker with Compose v2 (including support for `up --wait`) and Bash.
From the repository root on Linux, macOS or WSL, run

```sh
bash scripts/up.sh
```

The first build downloads base images, system packages and TypeScript, then
compiles the vendored SQLCipher library and embeds the web app. Allow a few
minutes. Open [localhost:7080](http://localhost:7080) and sign in as
`admin@localhost.test`. Find the initial password on the
`STRATA_ADMIN_PASSWORD` line in the newly generated `.env`. Keep that file
private. The script reuses an existing file, which must specify a password
of at least 16 characters and all three keys described below. Changing the file later won't reset an existing
account.

The app listens on the host's loopback interface. Use the exact localhost URL
above so the browser origin matches the configured URL. To check the service
or stop it, use

```sh
docker compose ps
docker compose logs app
docker compose down
```

The named data volume survives shutdown. Run `bash scripts/up.sh` again to
restart or rebuild. Removing the volume permanently deletes the workspace.

## Storage and recovery

The quickstart generates three independent 32-byte random keys in the host
`.env` file with owner-only permissions. SQLCipher protects `strata.db` with
`STRATA_DB_KEY` and `github.db` with `STRATA_GITHUB_DB_KEY`. The separate
`STRATA_INTEGRATION_KEY` protects integration credentials. Each value is 64
hexadecimal characters. The keys stay outside the data volume. Anyone with
Docker administrative access can inspect container environment values.

Save a secure copy of the original `.env` separately from your data backups.
Stop the app before taking a complete volume snapshot. Restore the matching
volume and keys together. The built-in SQLite backup and restore commands
are unavailable in this mode. Protect other volume files and backups too.

Missing, malformed or duplicate keys block startup. Replacing a key cannot
recover existing data. If a previous installation used plaintext databases,
keep its files and configuration intact. This quickstart requires a fresh
volume or a matching encrypted backup and performs no in-place conversion.

## Scope

This setup runs one workspace with a local administrator over HTTP. The
`STRATA_` variables and `cmd/strata` path are internal names. Legacy runs
outside Compose without either database key still open plaintext stores.

The quick start leaves hosted guild features disabled, including central
sign-in, guild switching, Dawn and connected Codex workers. It doesn't start
a separate job runner or configure external integrations or outbound mail.
Keep this configuration local.

## Run tests

To use only Docker, build the test stages. BuildKit can reuse successful test
layers. Add `--no-cache-filter web-test` or `--no-cache-filter go-test` to
the corresponding build to force a rerun with a compatible Buildx version.

```sh
docker build --target web-test .
docker build --target go-test .
docker build --target app -t dayguild:local .
```

For native tests on Linux, install Go 1.26, a C compiler, binutils, gzip,
OpenSSL development headers, Node.js 24 and TypeScript 5.9.3 on your PATH.
Then run

```sh
bash scripts/test.sh
```

Use `bash scripts/test.sh web` to compile TypeScript and run both Node test
directories, or `bash scripts/test.sh go` for the Go suite alone. The Go
script builds SQLCipher in a temporary directory, uses vendored Go dependencies
and sets `DAYGUILD_TEST_CIPHER=1`. Optional tests that require browser tooling,
external accounts or native clients remain opt-in.
