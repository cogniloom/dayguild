# Dayguild Codex worker

Each worker polls one trusted Dayguild HTTPS origin for **one person's** work. The worker starts an isolated Codex CLI 0.179.0 process per claim and never listens for inbound traffic. It processes one claim at a time. This implementation produces text and structured task outcomes. It cannot run project commands, deploy changes or grant approvals.

## Connect 2 and local Studio

Connect can stream projected progress and receive guidance and non-secret questions while it runs. Current personal runners manage Dawn conversations and goals. The [Studio guide](../../internal/studio/README.md) describes the separate interactive terminal included in the download. Studio uses its own profile and never accepts assignments over the network.

Run the core integration fixture with `DAYGUILD_TEST_NATIVE=1 go test -race -count=1 -run TestNativeConversation ./internal/codex`. Put the pinned executable on PATH. The test requires an available loopback socket. It gives the actual App Server a temporary private profile, supplies local model responses and verifies a native user question, answer, resume, goal, rename, archive, restore, fork and compaction across separate processes. Keep the offline-only sign-in tests separate.

## Dayguild Connect

Extract the entire archive into a private, permanent folder first. On Linux open **Start Dayguild Connect** in a graphical session with xdg-open and Zenity. On macOS open **Dayguild Connect.app** in Finder. The Apple Silicon preview lacks Developer ID signing and notarization. If macOS blocks launch, keep the security checks in place. Use a private Linux host or build from source on a trusted machine.

On Windows, check **Settings → System → About → System type** and download the Windows x64 or Windows ARM64 ZIP that matches your processor. Choose **Extract All**. In the extracted **Dayguild Connect** folder, double-click **Dayguild Connect.exe**. Keep the window open and leave the `engine` folder and helpers in place. The bundle includes Codex. The Windows preview is unsigned. If Windows blocks it, leave security protections enabled and contact your administrator. For the separate local terminal, open **Open Dayguild Studio.cmd**.

On first launch the app opens Dayguild in your default browser. Sign in, compare all eight digits against the local code and explicitly approve only a request you started. Complete the separate OpenAI device authorization in Dayguild. Only the public link identifier goes in the browser fragment. The polling secret stays on the connecting machine. Link requests expire after ten minutes. Reopen Connect to start over if the request expires. The site controls whether assignments may run in the background.

The native worker starts after approval and remembers the latest pairing in your private home folder. Reopening the app resumes the saved pairing. Temporary network failures use bounded delays. Keep the computer awake for assignments. A rejected credential stops the worker. After revocation, open Connect again to start a fresh pairing.

Automatic startup requires a separate opt-in. Accept the desktop prompt after linking or open the **Enable start at login** helper beside the app. Keep the extracted folder in place. This uses a user LaunchAgent on macOS, the user systemd manager on Linux, and the current user’s Run registry key on Windows. The Windows helpers are **Enable start at login.cmd** and **Disable start at login.cmd**. On the next login the background service resumes the pairing without opening a browser. If the worker crashes, the service manager or Windows supervisor retries after 30 seconds. Open **Disable start at login** to remove the startup entry and stop the supervised worker. Stop any foreground worker separately. Disconnect and unpair in Dayguild to revoke access.

For a macOS or Linux terminal, run `./dayguild-worker connect` to create a fresh link or `./dayguild-worker connect https://app.dayguild.com --headless` to print the link without opening a browser. To resume without any browser launch use `./dayguild-worker resume`. Use `./dayguild-worker autostart enable` or `./dayguild-worker autostart disable` to manage automatic startup. When building from source without a bundled Codex executable, install Codex CLI 0.179.0 on PATH. An alternate trusted HTTPS origin can be compiled with `-ldflags="-X main.defaultOrigin=https://your-host"`.

In Windows PowerShell, open the extracted folder and use `& ".\Dayguild Connect.exe" resume` to resume the last pairing. Use `connect` in place of `resume` for a new connection. To update the bundle, finish active runs, disable automatic startup if enabled, and quit Connect and Studio. Extract the full replacement bundle, reopen Connect, and re-enable startup if desired. The pairing stays under `%LOCALAPPDATA%\Dayguild.com` on a local fixed drive.

### Private headless Docker host without a pairing token

Use a machine exclusively controlled by the account owner. Keep its local console and Docker logs private. From the repository root run

```sh
docker build --target worker -f cmd/dayguild-worker/Dockerfile -t dayguild-connect:local .
docker run --name dayguild-connect --init --read-only --cap-drop ALL \
  --security-opt no-new-privileges --pids-limit 128 --cpus 1 --memory 1g \
  --tmpfs /tmp:rw,nosuid,nodev,size=128m,mode=1777 \
  --mount type=volume,source=dayguild-connect-private,target=/state \
  -e HOME=/state -e DAYGUILD_HEADLESS=1 dayguild-connect:local
```

Open the printed URL on your own browser, compare the code, approve the connection and authorize your own subscription. Restart with `docker start -a dayguild-connect`. This image uses the web approval path when no mode is supplied. The separate pre-paired configuration below uses a token file. Avoid unattended restart policies for a container waiting to pair.

### Rebuild self-contained archives

From the repository root on Linux with Go and Python 3.11 or newer, run

```sh
python3 cmd/dayguild-worker/package.py --fetch build/codex packages
(cd packages && sha256sum -c *.sha256)
python3 comparisons/build.py
python3 distribution/publish.py --packages packages --site build/site
```

The first command downloads missing pinned `@openai/codex` archives from npm. Omit `--fetch` to use only cached archives. Use the same Go, Python and compression library versions to reproduce bytes. The renderer writes the installers and downloads page into the specified site directory. Serve the four archives and their checksum files under `/downloads/files/` on the website. Production packages connect to `https://app.dayguild.com`. For staging, use a separate output directory, set `DAYGUILD_RELEASE_ORIGIN=https://app.dev.teraniq.com` for the builder and pass `--staging` to the renderer.

| Target | Input | Output |
| --- | --- | --- |
| Windows x64 | `codex-0.179.0-win32-x64.tgz` | `windows-amd64.zip` |
| Windows ARM64 | `codex-0.179.0-win32-arm64.tgz` | `windows-arm64.zip` |
| macOS Apple silicon | `codex-0.179.0-darwin-arm64.tgz` | `darwin-arm64.zip` |
| Linux x86-64 | `codex-0.179.0-linux-x64.tgz` | `linux-amd64.tar.gz` |

Run `python3 cmd/dayguild-worker/package.py INPUT_DIRECTORY OUTPUT_DIRECTORY` for all targets. Append target IDs such as `windows-amd64 windows-arm64` to build a subset. The script verifies pinned SHA-512 digests, packages the native CLI and required Windows helpers, pins the CLI’s SHA-256 inside the launcher, and generates checksums. Distribute only the output archives and checksums. The Mac app must be signed with a Developer ID and notarized on a Mac before public distribution. Recompute the final archive checksum after signing. The included CLI must remain byte-identical to the launcher pin. If re-signing that executable, update the pin during the build before signing the outer app.

Run `go test -race ./cmd/dayguild-worker` for offline link, retry, expiry, authorization failure, startup file and profile tests. Browser display is substituted during tests.

## Legacy manual token pairing

Use a computer you control. The standalone macOS and Linux workers require Codex CLI 0.179.0 on PATH. Windows uses the full Connect ZIP. In Dayguild open Codex settings, select your personal subscription and create your pairing token. From the directory containing the worker binary run

```sh
./dayguild-worker pair https://app.dayguild.com
```

On Windows, open PowerShell in the extracted folder and run the following command. In either example, substitute the HTTPS origin of your own Dayguild deployment.

```powershell
& ".\Dayguild Connect.exe" pair https://app.dayguild.com
```

Check the displayed origin. Read the background usage disclosure, type `yes`, and paste the token at the hidden prompt. Return to Dayguild for your temporary device code and approve it at OpenAI only if you initiated the connection. The pairing token remains a private bearer credential after its initial display. For staging, macOS and Linux store it with permissions 0600 under `~/.local/share/dayguild/pair-ID/`. Windows restricts access to the current user and SYSTEM under `%LOCALAPPDATA%\Dayguild Preview\pair-ID\`. Production builds for `https://app.dayguild.com` use `~/.local/share/dayguild.com/` or `%LOCALAPPDATA%\Dayguild.com\`. Quit the previous worker and link again after upgrading from the old domain. The old profile stays in its original directory. Keep these folders private. The worker does not use a previous Codex login.

Leave the worker running for background tasks. Ctrl+C stops it. Run `./dayguild-worker resume` to restart the last pairing, or `./dayguild-worker resume pair-ID` for a specific profile. Sign out from Dayguild's Codex settings while the worker is running, wait for the logged-out state, then unpair to revoke future claims. Use a fresh pairing for a different account. A personal worker never needs an operator token or API key.

For a local build run `CGO_ENABLED=0 go build -buildvcs=false -trimpath -o dayguild-worker ./cmd/dayguild-worker` from the Dayguild source directory.

## Consent and placement

* Choose `byos` on a machine or VM controlled solely by the person whose ChatGPT allowance will be used. The person pairs their worker, initiates device login from Dayguild, then approves their own code at OpenAI. A device flow must be enabled for the account. Never pair another person's subscription with an operator's shared service.
* Choose `byok` for one user's API billing. Allocate a separate container or VM, pairing and private state volume per user. Dayguild must supply that user's key as `apiKey` in each authenticated claim requiring Codex. Alternatively mount that user's secret read-only and set `DAYGUILD_KEY_FILE`. Never supply a site-wide key. The key goes to the App Server via stdio with ephemeral credential storage. No host OpenAI environment or Codex session is inherited.
* Only pair a gateway you trust to enforce ownership, spending limits, cancellation and project permissions. It can queue prompts that consume your usage whenever the worker is running. Prompts, instructions and previous thread context can reach OpenAI. Responses and progress go back to Dayguild. Device codes pass through the gateway during login. Disable request and response body logging for both worker routes, including at the reverse proxy.
* Use an empty, private, encrypted state volume. Codex stores personal-plan login state and thread history there. A logout clears the managed login, leaving thread files intact. Revoke the pairing and destroy the volume before reassigning or retiring a worker. Token rotation requires fresh state and a fresh conversation. Keep secrets and state out of the build context.

## Launch

From the repository root, build the image. Put your dedicated pairing token in a private file outside this tree, readable by the container user (UID 1000). Set `DAYGUILD_URL` to the HTTPS origin without a path and `PAIRING_FILE` to the absolute path to the secret. Use unique volume and container names per pairing. Review the consent and placement guidance before enabling the consent flag.

```sh
docker build -f cmd/dayguild-worker/Dockerfile -t dayguild-worker:local .
docker run --name dayguild-personal --init --restart unless-stopped \
  --read-only --cap-drop ALL --security-opt no-new-privileges \
  --cpus 1 --memory 1g --pids-limit 128 --ulimit core=0 \
  --tmpfs /tmp:rw,nosuid,nodev,size=128m,mode=1777 \
  --mount type=volume,source=dayguild-personal-state,target=/state \
  --mount type=bind,source="${PAIRING_FILE}",target=/run/secrets/pairing,readonly \
  -e DAYGUILD_URL -e DAYGUILD_MODE=byos -e DAYGUILD_CONSENT=yes \
  dayguild-worker:local
```

For API usage set `DAYGUILD_MODE=byok` and use a separate pairing. Restrict outbound access to the Dayguild origin and required OpenAI services. Do not mount the host workspace, SSH agent, home directory or Docker socket. Use a disk quota and monitor free space. If the sandbox fails, inspect the host security settings and pause work. Keep sandbox and approval checks enabled.

For an isolated Unix VM install the pinned Codex CLI in PATH, build with `go build -o dayguild-worker ./cmd/dayguild-worker`, and run as a dedicated unprivileged user under a supervisor with process-group cleanup, memory limits and bounded restart delay. Set `DAYGUILD_STATE` to a new absolute directory outside the system temp directory with permissions 0700 and `DAYGUILD_TOKEN_FILE` to the private pairing file. Supply the same URL, mode and consent variables as the container. Stop the worker immediately to disable all local processing. For a normal disconnect allow the logout job to finish before stopping it.

## Recovery

Claims use a 40 second HTTP timeout. Configure long polls below that limit. The worker checks its lease every 10 seconds, times out RPCs after 45 seconds, interrupts turns after 3 minutes without matching activity and limits each job to 15 minutes. A lease conflict stops work. A lost connection can delay cancellation and usage may have already been spent.

Initialization gets up to three attempts with fresh processes. Event delivery retries transient failures up to three times using the same lease. The gateway must fence stale leases and apply terminal outcomes once. A failed or interrupted turn is never restarted by this worker. Inspect uncertain jobs before explicitly requesting a continuation using the existing thread ID. A new claim always launches a fresh process. Stop or restart the container to recover a stuck worker process.

Run the offline tests with `go test -race ./internal/codex ./cmd/dayguild-worker`. They use a mock stdio child and in-memory HTTP transport. Live account authorization, policy eligibility, catalog availability, container limits and real billing require separate verification before production.

## Optional project proposals

Only an exclusive personal worker supports a local project mapping. Set all three variables on that worker. For example, set `DAYGUILD_PROJECT_ID` to the exact Dayguild base ID, `DAYGUILD_PROJECT_PATH=/approved` to a trusted read-only snapshot directory, and `DAYGUILD_PROJECT_FILES=plan.md,example.go` to the exact approved basenames. Mount only that snapshot read-only. Exclude credentials and unpublished content you cannot share with the provider and Dayguild task participants.

Matching assignment prompts include up to 12 explicitly named text files, 32 KiB combined. Chat and other projects receive no new snapshots. A proposed edit generates a private `proposal-*.json` file under the worker's state directory. Each entry contains the approved basename, original SHA-256 digest and proposed full content. The worker blocks that task for review even if auto-close is enabled. Compare each digest with the current source, inspect changes and apply manually only if authorized. Removing a local mapping stops new snapshots. Previous prompts and conversation threads may still contain past snapshots.

## Offline sign-in verification

Run `go test -race ./internal/codex -run TestSubscriptionPipeline` for a simulated device approval, connected status, model catalog, reply, blocked task, disconnect and signed-out check. For the real CLI protocol check use a network-disabled sandbox with Codex 0.179.0 on PATH and run `DAYGUILD_TEST_CLI=1 go test -count=1 -v ./internal/codex -run CLI`. That test expects the device-code request to fail at the network boundary and checks ephemeral key storage using a dummy sentinel. It cannot verify live approval or account eligibility.

For full UI exercises against a disposable HTTPS test gateway only, compile `go build -buildvcs=false -o /tmp/dayguild-mockcli/codex ./internal/codex/testdata/fake` and prepend that directory to PATH for the worker process only. Use separate temporary state and a dedicated test pairing. The simulated code TEST-ONLY completes after four seconds without visiting any URL. This fake models a successful exchange and must never be installed on a real worker.
