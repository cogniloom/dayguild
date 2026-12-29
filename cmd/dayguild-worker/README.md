# Dayguild Codex worker

Each worker polls one trusted Dayguild HTTPS origin for **one person's** work. The worker starts an isolated Codex CLI 0.179.0 process per claim and never listens for inbound traffic. By default it handles one request at a time. Personal workers can enable local execution and automatic review on the paired computer.

## Agent tools

Dawn chat, specialist assignments, coordination and independent QA can use MCP. Project information is retrieved on demand through `project_status`. Use `dayguild_tools` to discover permitted operations and `dayguild_call` to run them. Look up an exact name to see its access and arguments. Read current versions before edits and verify the saved result. No project inventory is preloaded. A temporary grant authorizes only the live turn.

Dawn can save your agent instructions from chat, individually or in a version-checked batch of up to 32. Your model and reasoning preferences stay unchanged. Background agents can update permitted work in their assigned project. Independent QA remains read-only. Personal profiles, credentials and human approvals are outside the assignment catalog.

Install the current bundle and run `dayguild resume` when idle. Personal Connect uses the matching local Codex profile by default for the member's own work, including automatic assignments. Chat, assignments and reviews use the enabled plugins, skills, apps and MCP servers available to that profile. Enabled hooks trusted or managed by Codex can run automatically in the background. A command hook may run a local program and receive task context. Review those programs and their data destinations before pairing. The local execution grant separately controls agent shell commands and project writes. The installed Codex account and workspace must both match the pairing. Local sessions can appear in the Codex history. Only threads registered for this pairing can be opened through Dayguild. Signing out of Connect leaves the desktop login alone. Hosted API jobs and delegated credentials never receive a desktop profile.

Run `dayguild tools status` to check the selected profile and reported tools without a model turn. The hook count includes enabled trusted or managed hooks returned by Codex in the discovery directory. Project-specific hooks can differ. This inventory does not test external services. Use `dayguild tools paired` to keep work on the separate Connect profile or `dayguild tools profile` to restore the default. Changing this setting restarts the service. Wait until idle before switching. Start a new chat when switching profiles. Native app availability depends on the account and service environment. Only existing connections are available. Complete new sign-ins in Codex.

Local command execution requires its own permission. With execution enabled, chat has a scratch directory. QA can inspect the project and run tests while the deliverable stays read-only. App and MCP permissions are independent of the filesystem. Check the permissions on connected services before enabling unattended work.

## Connect 2 and local Studio

Run `dayguild version` (or `./dayguild-worker version` from the extracted Linux folder) to check that executable's Connect version and platform. When a personal profile has started on a compatible build, the command also prints its installation ID. You can compare the ID with the host list while the service is running. The service reports these three fields to the Guild during work polling. The ID is random and stays in the profile across upgrades. The Guild shows the version last reported by the running service, which may differ from a newly installed executable until you run `dayguild resume` when idle.

Connect can stream projected progress and receive guidance and non-secret questions while it runs. Current personal runners manage Dawn conversations and goals. The [Studio guide](../../internal/studio/README.md) describes the separate interactive terminal included in the download. Studio uses its own profile and never accepts assignments over the network.

Run the core integration fixtures with `DAYGUILD_TEST_NATIVE=1 go test -race -count=1 -run TestNative ./internal/codex`. Put the extracted bundle directory on PATH so the code mode host sits beside the pinned executable. The test requires an available loopback socket. It gives the actual App Server a temporary private profile, supplies local model responses and verifies a native user question, answer, resume, goal, rename, archive, restore, fork and compaction across separate processes. Keep the offline-only sign-in tests separate.

## Dayguild Connect

Extract the entire archive into a private, permanent folder first. On Linux open **Start Dayguild Connect** in a graphical session with xdg-open and Zenity. On macOS open **Dayguild Connect.app** in Finder. The Apple Silicon preview lacks Developer ID signing and notarization. If macOS blocks launch, keep the security checks in place. Use a private Linux host or build from source on a trusted machine.

On Windows, check **Settings → System → About → System type** and download the Windows x64 or Windows ARM64 ZIP that matches your processor. Choose **Extract All**. In the extracted **Dayguild Connect** folder, double-click **Dayguild Connect.exe**. Leave the `engine` folder and helpers in place. The bundle includes Codex. The Windows preview is unsigned. If Windows blocks it, leave security protections enabled and contact your administrator. For the separate local terminal, open **Open Dayguild Studio.cmd**.

On first launch the app opens Dayguild in your default browser. Approval starts a background service and lets agents use tools from your matching Codex profile. Sign in, compare all eight digits against the local code and explicitly approve only a request you started. Complete the separate OpenAI device authorization in Dayguild. Only the public link identifier goes in the browser fragment. The polling secret stays on the connecting machine. Link requests expire after ten minutes. Reopen Connect to start over if the request expires. The site controls whether assignments may run in the background.

The native worker starts after approval and remembers the latest pairing in your private home folder. Reopening the app resumes the saved pairing. Temporary network failures use bounded delays. Keep the computer awake for assignments. A rejected credential stops the worker. After revocation, open Connect again to start a fresh pairing.

Pairing and resume install and start the service immediately. Wait for startup confirmation before closing SSH or the terminal. Linux uses systemd with user lingering. macOS installs a LaunchDaemon with administrator approval and runs it as the pairing user. Windows uses a limited Task Scheduler job at boot and needs permission to register it and sign in as a batch job. Use the same account in an elevated PowerShell if needed. Open **Disable background service** or run `autostart disable` to stop and remove the service. Linux lingering stays enabled for other services. Disconnect and unpair in Dayguild to revoke access.

For a macOS or Linux terminal, run `./dayguild-worker connect` to create a fresh link or `./dayguild-worker connect https://app.dayguild.com --headless` to print the link without opening a browser. To resume without any browser launch use `./dayguild-worker resume`. Use `./dayguild-worker autostart enable` or `./dayguild-worker autostart disable` to manage automatic startup. When building from source without a bundled Codex executable, install Codex CLI 0.179.0 on PATH. An alternate trusted HTTPS origin can be compiled with `-ldflags="-X main.defaultOrigin=https://your-host"`.

In Windows PowerShell, open the extracted folder and use `& ".\Dayguild Connect.exe" resume` to resume the last pairing. Use `connect` in place of `resume` for a new connection. To update the bundle, finish active runs, disable the background service and quit Studio. Extract the full replacement bundle, then reopen Connect. The pairing stays under `%LOCALAPPDATA%\Dayguild.com` on a local fixed drive.

### Private headless Docker host without a pairing token

Use a machine exclusively controlled by the account owner. Keep its local console and Docker logs private. From the repository root run

```sh
docker build --target worker -f cmd/dayguild-worker/Dockerfile -t dayguild-connect:local .
docker run --detach --name dayguild-connect --init --read-only --cap-drop ALL \
  --security-opt no-new-privileges --pids-limit 128 --cpus 1 --memory 1g \
  --tmpfs /tmp:rw,nosuid,nodev,size=128m,mode=1777 \
  --mount type=volume,source=dayguild-connect-private,target=/state \
  -e HOME=/state -e DAYGUILD_HEADLESS=1 dayguild-connect:local
docker logs --follow dayguild-connect
```

Open the printed URL, compare the code, approve the connection and authorize your own subscription. Ctrl+C stops following logs. Once paired, use `docker update --restart unless-stopped dayguild-connect` to resume after reboot. Use `docker stop dayguild-connect` to stop the service.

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

Run `python3 cmd/dayguild-worker/package.py INPUT_DIRECTORY OUTPUT_DIRECTORY` for all targets. Append target IDs such as `windows-amd64 windows-arm64` to build a subset. Set `DAYGUILD_RELEASE_ORIGIN` to the intended deployment before building. The script verifies pinned SHA-512 digests, packages the native CLI, code mode host and required Windows helpers, embeds SHA-256 pins for the CLI and host in the launcher, and generates checksums.

Bump `internal/codex/connect.version` for each Connect release independently of the bundled Codex CLI. Publish each archive with its `.sha256` and `.version` files in the server's downloads directory. The version file contains the Connect release number and the archive SHA-256 separated by one space. The Mac app must be signed with a Developer ID and notarized on a Mac before public distribution. Recompute the final archive checksum in both files after signing. The CLI and code mode host must each match the launcher's pin. If signing either executable, update its pin during the build before signing the outer app.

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

Check the displayed origin. Read the background usage disclosure, type `yes`, and paste the token at the hidden prompt. Return to Dayguild for your temporary device code and approve it at OpenAI only if you initiated the connection. The pairing token remains a private bearer credential after its initial display. For staging, macOS and Linux store it with permissions 0600 under `~/.local/share/dayguild/pair-ID/`. Windows restricts access to the current user and SYSTEM under `%LOCALAPPDATA%\Dayguild Preview\pair-ID\`. Production builds for `https://app.dayguild.com` use `~/.local/share/dayguild.com/` or `%LOCALAPPDATA%\Dayguild.com\`. Quit the previous worker and link again after upgrading from the old domain. The old profile stays in its original directory. Keep these folders private. Connect requires its own login before agents can use the tools in a matching local Codex profile. Use `dayguild tools paired` to keep the profiles separate.

The service runs after logout. Use `./dayguild-worker autostart disable` to stop it. Run `./dayguild-worker resume` to restart the last pairing, or `./dayguild-worker resume pair-ID` for a specific profile. Sign out from Dayguild's Codex settings while the worker is running, wait for the logged-out state, then unpair to revoke future claims. Use a fresh pairing for a different account. A personal worker never needs an operator token or API key.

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
docker run --detach --name dayguild-personal --init --restart unless-stopped \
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

Initialization gets up to three attempts with fresh processes. An event delivery gets up to three tries. On a transient network failure, Connect can resend the same terminal event with the same lease for up to 32 seconds. The gateway rejects expired leases. Connect waits for acknowledgement of its first progress report before calling `turn/start`.

With autonomous project execution enabled, the installed bundle checks the CLI and the code-mode helper at launch and checks for replacements before accepting work. A damaged bundle blocks work. Reinstall Connect to restore the pinned files. The next healthy claim resumes the queue without a task reset.

When the gateway requests a receipt check, Connect reads only matching local session records. It sends a verdict and the identifiers provided by the gateway. It never uploads the log. Ambiguous, missing, oversized or incomplete records cannot authorize replay. The gateway can issue a fresh lease only for eligible work with verified failure before tool execution. Inspect uncertain outcomes in Dawn before manually retrying. Restarting a worker does not reset the retry limit.

Run the offline tests with `go test -race ./internal/codex ./cmd/dayguild-worker`. They use a mock stdio child and in-memory HTTP transport. Live account authorization, policy eligibility, catalog availability, container limits and real billing require separate verification before production.

## Agent execution with Approve for me

Use an updated, paired personal Connect worker. This is a local choice for each pairing. The installation starts with execution off. Check for active tasks first because changing the settings restarts the service. The commands below use the installer’s `dayguild` launcher. For a manually extracted archive, replace `dayguild` with `./dayguild-worker` on macOS and Linux or `& ".\Dayguild Connect.exe"` in Windows PowerShell.

```sh
dayguild execution approve-for-me
dayguild execution status
```

This enables assignments to edit local project files, run commands, test changes and search the web. Codex reviews requests for additional access. Work, reviews and coordination consume the connected account's allowance. The worker checks the effective project, sandbox and automatic reviewer before starting a turn. An unavailable or denied review never silently enables unrestricted access.

To configure a local override, use the following controls. In **Codex → Agent execution → Configure on this computer**, find the ID of an active project. Use `dayguild execution status PROJECT_ID` to print its folder. To work with an existing checkout, run `dayguild execution bind PROJECT_ID FOLDER` locally. Binding changes the folder used for future tasks and leaves existing files in place. Only choose a trusted project directory whose contents may be processed by Codex. Avoid directories with credentials, private data or unrelated work. Different projects cannot share overlapping directories. Use `dayguild execution unbind PROJECT_ID` to return to the project's managed folder.

The default is four parallel sessions. Append a number from 1 to 4 to set the limit, as in `dayguild execution approve-for-me 2`. By default, work in a given project runs in sequence. Dawn checks eligible blocked tasks when ordinary work runs out. Independent QA receives a fresh thread with a read-only project and temporary build space. In **Codex → My Codex defaults**, members can opt in to **Let Dawn handle reviews and fixes**. This covers eligible existing and new single-agent tasks. Independent QA can accept verified work and send failures back to Dawn. Explicitly requested deployments use a separate release review and a final QA pass. External permissions and mandatory command approvals still apply. The owner can also enable virtual hiring under **Agent profiles**. With both settings enabled, Dawn may add one shared specialist per assignment without an individual approval. Unconfirmed outcomes require reconciliation.

Use `dayguild execution autonomy off` to pause automatic coordination and QA while keeping tools, or `dayguild execution autonomy on` to resume. Use `dayguild execution off` to remove local execution settings and mappings. It does not erase project files. Only the paired computer can enable execution. Hosted API-key workers, scoped tokens and older gateways do not support it.

### Required human approval

Keep Approve for me enabled. When Codex requires a person to authorize a command, open **Decisions** while the run is active. Review the command, working folder and reason, then choose **Approve once** or **Decline**. This sends your choice to the waiting Codex turn. The prompt can expire after three minutes of inactivity or when the run ends. Expiry never grants permission. Never include secrets in commands. The signed-in owner can see the command and working folder in Dayguild while approval is pending. Other projects can continue using available slots.

For a supported connector, review a one-time tool request or a fixed-choice form in the live conversation. Declining lets the conversation continue. Complete sign-in and other verification in Codex. Connect declines URL, credential and broader filesystem or network permission requests.

## Optional project proposals

For proposals without execution, a personal worker supports a separate one-launch snapshot grant. Turn off local execution before using this grant. Set all three variables on that worker. For example, set `DAYGUILD_PROJECT_ID` to the exact Dayguild base ID, `DAYGUILD_PROJECT_PATH=/approved` to a trusted read-only snapshot directory, and `DAYGUILD_PROJECT_FILES=plan.md,example.go` to the exact approved basenames. Mount only that snapshot read-only. Exclude credentials and unpublished content you cannot share with the provider and Dayguild task participants.

Matching assignment prompts include up to 12 explicitly named text files, 32 KiB combined. Chat and other projects receive no new snapshots. A proposed edit generates a private `proposal-*.json` file under the worker's state directory. Each entry contains the approved basename, original SHA-256 digest and proposed full content. The worker blocks that task for review even if auto-close is enabled. Compare each digest with the current source, inspect changes and apply manually only if authorized. Removing a local mapping stops new snapshots. Previous prompts and conversation threads may still contain past snapshots.

## Offline sign-in verification

Run `go test -race ./internal/codex -run TestSubscriptionPipeline` for a simulated device approval, connected status, model catalog, reply, blocked task, disconnect and signed-out check. For the real CLI protocol check use a network-disabled sandbox with Codex 0.179.0 on PATH and run `DAYGUILD_TEST_CLI=1 go test -count=1 -v ./internal/codex -run CLI`. That test expects the device-code request to fail at the network boundary and checks ephemeral key storage using a dummy sentinel. It cannot verify live approval or account eligibility.

For full UI exercises against a disposable HTTPS test gateway only, compile `go build -buildvcs=false -o /tmp/dayguild-mockcli/codex ./internal/codex/testdata/fake` and prepend that directory to PATH for the worker process only. Use separate temporary state and a dedicated test pairing. The simulated code TEST-ONLY completes after four seconds without visiting any URL. This fake models a successful exchange and must never be installed on a real worker.

### Link a working folder from the WebUI

With execution enabled, open **Agents & Codex → Project workspaces**. Each unlinked project has a private working folder that Connect creates on first use. Register your sources once on the paired computer while it is idle. Choose either method for each source.

* Run `dayguild execution sources OWNER/APP OWNER/SITE` to create two independent working copies with the computer's GitHub access. Supply names in place of the examples. Connect does not pull over existing changes.
* From a trusted development folder, run `dayguild execution source APP .`. The agent can edit this folder directly. Keep credentials and unrelated files outside it.

The private list shows the labels you registered. A project name match is a suggestion. Check the folders and computer in **Link matches**, or pick a folder for a single project. A folder belongs to one project at a time. **Ready** means the paired computer acknowledged the mapping. It does not guarantee that builds, service logins or test devices are available. Dawn may recheck eligible tasks waiting on missing sources using your Codex allowance. A link does not approve any other action.

**Unlink** leaves the working files intact. Use `dayguild execution remove-source LABEL` to withdraw a folder from the list on that computer. Local overrides made with `execution bind` still take precedence. The legacy `execution status PROJECT_ID` lookup reports only the local binding or default folder. Use the WebUI for managed links and `dayguild execution status` for the label-to-folder list.

### Run independent issues in parallel

For clean Git repositories, run `dayguild execution isolation on` while idle before linking. This setting applies to all WebUI links on the computer. Changing it holds existing links until restored or explicitly relinked. Use `dayguild execution isolation off` for folders that need an existing local development environment.

Each issue starts from the local committed HEAD in a separate private, detached Git checkout. Subsequent turns, handoffs and QA reuse that issue's files. Two agents never write to the same issue at the same time within a member's queue. Existing copies stay on disk. They do not automatically pull, merge or publish. Allow disk space for a full copy per issue. Untracked files, local dependencies, submodule contents and remote credentials are not copied. Use a full, clean checkout without shared object stores or executable filters.

### Publish results from a linked project

Connect can send declared media directly to the project owner's private storage. Enable this separately on the paired computer with `dayguild execution publish PROJECT_ID https://project.account.workers.dev`. Optional source and playable build grants are described in [the publishing guide](../../docs/publisher.md). Use `dayguild execution unpublish PROJECT_ID` to remove local permission.

### Resolve a stopped run

Open **Needs you** on Dawn, in the sidebar or from a project. Start with the largest group. Select only tasks that can use the same new information, then **Send & resume**. Each selected issue receives a shared comment. If delivery stops, check which updates were confirmed before sending more. Approval shares the result with the issue and closes it. Verify any previous side effects before retrying uncertain work. Answer questions and review command requests separately in **Decisions**.
