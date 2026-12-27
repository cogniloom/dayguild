# Connect administration

## Command reference

Use these commands with an installation from Bash or PowerShell. A manual install uses a different first word. Open the extracted directory and substitute the launcher from the table. Preserve the quotes around paths with spaces.

| Shell | Launcher |
| --- | --- |
| Windows PowerShell | `& ".\Dayguild Connect.exe"` |
| macOS Terminal | `"./Dayguild Connect.app/Contents/MacOS/dayguild-worker"` |
| Linux shell | `./dayguild-worker` |
| Script install | `dayguild` |

### Invocation

```text
dayguild
dayguild version
dayguild connect [https://origin] [--headless]
dayguild pair https://origin
dayguild resume [pair-ID]
dayguild autostart enable
dayguild autostart disable
dayguild tools status|paired|profile
dayguild execution status [PROJECT_ID]
dayguild execution approve-for-me [1-4]
dayguild execution bind PROJECT_ID FOLDER
dayguild execution unbind PROJECT_ID
dayguild execution autonomy on|off
dayguild execution off
dayguild studio
```

| Form | Effect |
| --- | --- |
| No arguments | Loads the current profile. Without one it starts a browser pairing. An explicit environment mode changes this behavior. |
| `version` | Shows the local Connect version, system and current installation ID when available. |
| `connect` | Creates a fresh link. The public default origin is `https://app.dayguild.com`. Use a bare trusted HTTPS origin without a path, query or fragment. |
| `--headless` | Prints a link for use in another browser. Can also be used with the automatic launcher. |
| `pair` | Advanced interactive enrollment using a token created in Codex settings. Check the host, type `yes`, then enter the token at the hidden prompt. |
| `resume` | Loads the named local profile or the current one. No browser launch. Example ID format is `pair-12345`. |
| `autostart` | Starts or removes the background service. Registration requires a current pairing. |
| `tools` | Inspect tools with `status`, select Connect alone with `paired` or restore the matching local Codex profile with `profile`. |
| `execution` | Inspect local execution with `status`. Enable project work with `approve-for-me` or remove execution settings and folder mappings with `off`. |
| `studio` | Starts a separate interactive terminal client. |

To inspect status, use **Codex → Check connection**. Use `dayguild autostart disable` to stop the service. A Studio session exits with `quit`.

Personal Connect uses the local Codex profile by default when its account and workspace match the pairing. Agents can use authorized apps, MCP servers, plugins and skills in chats and assignments. Hosted workers and containers do not inherit this profile. Wait for active runs to finish before changing settings. Switching profiles restarts the service. Start a new chat after switching.

Local command execution starts off. With `dayguild execution approve-for-me`, Codex reviews requests for additional access. Assignments may edit project files and run commands. Work in a given project stays sequential, with four projects in parallel by default. Append a number from 1 to 4 to `dayguild execution approve-for-me` to change this limit. Use `dayguild execution bind PROJECT_ID FOLDER` for a trusted checkout. Inspect the selected folder with `dayguild execution status PROJECT_ID`. QA has read-only project access and scratch space for checks.

## File locations and ownership

These paths apply to **dayguild.com** builds. Preview builds and installations from older domains use different roots. Paths containing `…` describe patterns. Never paste the ellipsis as a directory name.

| Purpose | macOS and Linux | Windows |
| --- | --- | --- |
| Installer launcher | `~/.local/bin/dayguild` | User Path includes the bin folder below |
| Program root | `~/.local/share/dayguild-connect/` | `%LOCALAPPDATA%\Programs\Dayguild Connect\` |
| Current payload | `release-<sha256>/` under program root | `bin\` under program root |
| Private profile | `~/.local/share/dayguild.com/` | `%LOCALAPPDATA%\Dayguild.com\` |
| Interactive sessions | `studio/` under private profile | `studio\` under private profile |

### Profile contents

```text
dayguild.com/                 Windows uses Dayguild.com
├── current                   local ID of the last saved pairing
├── pair-…/
│   ├── origin                HTTPS endpoint
│   ├── token                 private runner credential
│   └── state/                worker-owned state and proposals
│       └── proposal-….json   only if a grant produced edits
└── studio/                   separate Codex home and work area
```

Keep the profile on a private local disk. Exclude it from shared folders, support archives and source control. Never display `token` or copy it to another machine. The state is bound to the pairing. Use a fresh profile for a new worker.

### Confirm the selected program

```bash
command -v dayguild
readlink "$HOME/.local/bin/dayguild"
```

```powershell
Get-Command dayguild -All | Select-Object -ExpandProperty Source
```

If a second copy wins command resolution, stop it before testing the intended installation. The manual archive location is wherever you extracted it.

## Manage the Connect background service

Pairing and resume start a service under your account. It runs after logout and reboot. After startup, you can close SSH. Keep the computer awake and online. **Allow background work on assignments** is a separate account preference.

### Start or repair the service

Keep the bundle in place. Let any old terminal worker finish its jobs, then stop it with Ctrl+C. Run `dayguild resume`, use `dayguild autostart enable` or open **Enable background service** to use the saved pairing. Check **Codex → Check connection**. Preview and public builds share one service entry.

### Windows

Task Scheduler runs Connect immediately and at boot. If registration fails, retry `dayguild resume` in an administrator PowerShell as the pairing user. Verify batch logon rights and **Online** status. S4U restricts network and encrypted file access.

```powershell
Get-ScheduledTask -TaskName ('Dayguild Connect ' + [Security.Principal.WindowsIdentity]::GetCurrent().User.Value)
```

### macOS

Approve the administrator prompt to install a system LaunchDaemon. It runs the worker as your account. Over SSH, sudo may request approval. The service retries failed exits with a 30-second throttle. Inspect its state privately with

```shell
launchctl print "system/com.teraniq.dayguild.connect.$(id -u)" | grep 'state ='
```

### Linux

The user unit is `~/.config/systemd/user/dayguild-connect.service`. It waits 30 seconds before restarting after a failure. Check for an active user unit and `Linger=yes` so Connect runs after logout and at boot. Without user systemd, use the Docker runner.

```bash
systemctl --user status dayguild-connect.service
loginctl show-user "$(id -u)" -p Linger
```

### Stop the service

Use **Disable background service** or run the following command as the same user before moving or removing Connect.

```text
dayguild autostart disable
```

This stops the worker and removes its startup entry. Linux lingering stays enabled because other services can use it. The pairing remains available for `dayguild resume`. To revoke access, disconnect and unpair while the worker is still online.

## Headless and container operation

On a privately controlled computer, keep the terminal and logs private. Do not send a link or pairing token to a remote administrator. Use persistent storage. The runner initiates the network connection.

### Terminal without a desktop

```sh
dayguild connect https://app.dayguild.com --headless
```

Open the printed URL yourself on a second device. Compare the digits against the terminal, then authorize both Dayguild and OpenAI. Wait for `Dayguild Connect is running in the background.` You can then close SSH. To restart the service manually, run `dayguild resume`.

### Personal Docker container

From a reviewed checkout of [cogniloom/dayguild](https://github.com/cogniloom/dayguild), build the worker target. Read the private container logs for initial authorization. The private named volume survives a container restart.

```bash
docker build --target worker -f cmd/dayguild-worker/Dockerfile \
  -t dayguild-connect:local .

docker run --detach --name dayguild-connect --init --read-only \
  --cap-drop ALL --security-opt no-new-privileges \
  --pids-limit 128 --cpus 1 --memory 1g \
  --tmpfs /tmp:rw,nosuid,nodev,size=128m,mode=1777 \
  --mount type=volume,source=dayguild-connect-private,target=/state \
  -e HOME=/state -e DAYGUILD_HEADLESS=1 dayguild-connect:local
docker logs --follow dayguild-connect
```

Complete both sign-ins. Wait for **Online** and **Authorized**. Press Ctrl+C to stop following the logs. Run `docker update --restart unless-stopped dayguild-connect` after pairing. Use `docker stop dayguild-connect` and `docker start dayguild-connect` to stop and resume the service.

**Retirement** · Disconnect and unpair while the container can reach Dayguild. Stop and remove the named container. The private volume remains. Review proposals and local history before deleting that volume.

## Runner environment reference

The normal desktop launcher requires no environment configuration. A service can use pre-provisioned settings. These take effect on the worker process. Set them in the service manager or container that starts the worker.

| Variable | Value and behavior |
| --- | --- |
| `DAYGUILD_HEADLESS` | `1` prints the link when pairing. Does not grant consent. |
| `DAYGUILD_MODE` | A nonempty value selects explicit configuration on a no-argument launch. Use `byos` for a personal runner. |
| `DAYGUILD_CONSENT` | Explicit configuration requires `yes` after the account owner has reviewed processing and background usage. |
| `DAYGUILD_URL` | Bare HTTPS origin of the trusted app. Do not include an API route. |
| `DAYGUILD_TOKEN_FILE` | Path to a private pairing token file. The program trims whitespace. Empty files and files over 16,384 bytes fail. |
| `DAYGUILD_STATE` | Absolute private state directory for this pairing alone. Start empty. Keep the same path for restarts. |
| `DAYGUILD_KEY_FILE` | Optional key file for key-based mode. Leave unset for a subscription runner. |
| `DAYGUILD_PROJECT_ID` | Exact project identifier for the optional local grant. |
| `DAYGUILD_PROJECT_PATH` | Absolute canonical grant directory. |
| `DAYGUILD_PROJECT_FILES` | Comma-separated list of approved basenames. |

### Explicit service configuration

Use **Codex → Advanced → Create pairing token** only on the account owner's machine. Provision the file through your protected secret store. The example assumes a compatible `codex` executable on PATH and a worker built from source.

```sh
DAYGUILD_MODE=byos DAYGUILD_CONSENT=yes \
DAYGUILD_URL=https://app.dayguild.com \
DAYGUILD_TOKEN_FILE=/run/secrets/dayguild-pairing \
DAYGUILD_STATE=/srv/dayguild/private-state ./dayguild-worker
```

If a normal launch reports a consent or token-file error, check the service environment for a stale mode override. Unset the explicit mode to return to saved local pairing.

## Grant read access to selected files

Snapshot grants require local execution to be off. Connected services may have separate access. A personal worker may attach selected snapshots to matching task runs. Their content goes to the model provider. Use the included non-sensitive examples for the first check.

1. In the project URL copy the ID between `#base/` and the following slash. Stop competing copies of the worker.
2. Open the manual’s `examples` directory. Confirm `brief.md` and `scope.txt` contain only content you may share. Replace the sample project ID in the appropriate command.

```bash
DAYGUILD_PROJECT_ID='replace-with-project-id' \
DAYGUILD_PROJECT_PATH="$(pwd -P)" \
DAYGUILD_PROJECT_FILES='brief.md,scope.txt' \
dayguild resume
```

```powershell
$env:DAYGUILD_PROJECT_ID = 'replace-with-project-id'
$env:DAYGUILD_PROJECT_PATH = (Get-Location).Path
$env:DAYGUILD_PROJECT_FILES = 'brief.md,scope.txt'
dayguild resume
```

3. Assign a task asking for the pilot percentage and stop condition in the two files. Expect **5%** and **two failed checks**. A Dawn chat or task in a different project receives no grant.

### Input contract

- One non-root canonical directory. No symlink components, nested paths or symlinked files. Up to 12 regular files, 32,768 bytes combined, UTF-8 without NUL.
- Start filenames with an ASCII letter or digit. Remaining stem characters can include letters, digits, dot, underscore and hyphen. Maximum stem length is 101 characters.
- Extensions are `.md .txt .go .ts .css .html .py .rs .js .swift .kt` in lowercase. Separate names with commas and no spaces.

### Changes and revocation

Proposed whole-file replacements land in `pair-…/state/proposal-….json`. The result is blocked for local review. Compare each original with its recorded digest before applying a change yourself. Run `dayguild autostart disable` and close the shell. Resume from a clean environment to revoke future access.

## Upgrade, move or roll back

**Change window** · Record the working launcher path, login setting and the current assignment preference. Preserve the previous verified bundle. Make sure a person can review any interrupted work.

### Identify the running copy

Open **Agents & Codex → Connected hosts**. The owner sees all personal installations in the Guild. Other members see their own. Match the ID with `dayguild version`. Offline hosts retain their last reported version. **Update** opens the matching download and local installation steps. **Get Connect** lets you choose a system if an older worker cannot identify itself.

### Upgrade in place

1. Under **Codex → My Codex defaults** pause automatic assignments and save. Check **Dawn → Activity & assignments**. Let active work finish.
2. Run `dayguild autostart disable` using the existing launcher. Quit Studio and stop any legacy terminal worker.
3. Download a fresh installer. Check its source. Run the platform installation steps as the original OS user. For manual installs, extract the complete new bundle in a separate directory.
4. Confirm the selected path. Run `dayguild resume`. Refresh **Connected hosts** and confirm the same installation reports the new version. Verify **Online** and **Authorized** under Codex and request a small test response.
5. Run `dayguild tools status` before restoring the assignment preference. Verify the service after signing back in before retiring the previous version.

### What changes

| Method | Program files | Pairing |
| --- | --- | --- |
| Bash | A versioned `release-<digest>` directory and a replaced command link | Kept outside the program tree |
| PowerShell | New `bin` directory. A previous installation can remain under `previous-…` | Kept under the user profile |
| Archive | New extraction directory chosen by the user | Reused under the same user and build channel |

### Rollback or replacement computer

If the new build fails its acceptance check, stop it and disable its startup entry. Run the previously verified full bundle directly with `resume`. Do not mix the engine from one release with a launcher from another. Inspect pending runs before resuming automation.

For another computer, finish work on the old machine. Disconnect and unpair it. Sign out of Studio separately, install on the replacement and pair again. Keep any needed proposals before removing old state. Never copy a worker credential to migrate a pairing.

## Uninstall on Windows

**Scope** · A program uninstall can preserve local state. Permanent retirement also revokes access and, if requested, removes local history. Your Guild and cloud records remain on Dayguild.

### 1. Revoke a retired device

Leave Connect running while you open **Codex** in the correct Guild. Choose **Disconnect** when offered. Wait for the account state to change, then choose **Unpair** and verify **Unpaired**. For a reinstall that keeps the pairing, skip revocation.

In Studio enter `logout`, confirm and then `quit` if retiring that session. Preserve any required proposals or history first.

### 2. Remove the startup entry

Run the following from the original account before removing the program. With a ZIP install, use **Disable background service.cmd** beside the executable.

```powershell
dayguild autostart disable
```

Stop any remaining foreground workers with Ctrl+C. If the launcher was removed first, restore the verified bundle at its old path to run the disable helper.

### 3. Remove the program

- **ZIP** · Move the dedicated extracted folder and its helpers to the Recycle Bin.
- **PowerShell** · Open **Edit environment variables for your account → User variables → Path → Edit**. Remove only the entry for `%LOCALAPPDATA%\Programs\Dayguild Connect\bin`. Open the parent Connect directory in Explorer. Verify `bin\.dayguild-install` and review any `previous-…` copies. Move the Connect installation directory to the Recycle Bin.

In a new PowerShell window check both entries. Expect no output.

```powershell
Get-Command dayguild -ErrorAction SilentlyContinue
Get-ScheduledTask -TaskName ('Dayguild Connect ' + [Security.Principal.WindowsIdentity]::GetCurrent().User.Value) -ErrorAction SilentlyContinue
```

### 4. Optional local erasure

Only after reviewing all pairings and Studio history, remove `%LOCALAPPDATA%\Dayguild.com\`. Emptying the Recycle Bin may make recovery impossible. Leave unrelated Codex profiles intact.

## Uninstall on macOS and Linux

**Reinstalling locally** · Preserve the profile. For a permanent retirement, first finish work and revoke access while Connect can still reach Dayguild. In **Codex**, select **Disconnect**, wait, then **Unpair**. Verify **Unpaired**. In Studio enter `logout`, confirm, then `quit`.

### 1. Stop supervision

Run `dayguild autostart disable` before moving any files. For manual installations use the **Disable background service** helper with the `.command` or `.sh` extension. Stop independent foreground copies with Ctrl+C.

| Platform | Check the following file is gone |
| --- | --- |
| macOS | `/Library/LaunchDaemons/com.teraniq.dayguild.connect.<uid>.plist` |
| Linux | `~/.config/systemd/user/dayguild-connect.service` |

### 2. Identify exactly what belongs to Connect

For a Bash install, inspect the link and target. The expected target begins inside `$HOME/.local/share/dayguild-connect/release-`.

```bash
readlink "$HOME/.local/bin/dayguild"
ls -ld "$HOME/.local/share/dayguild-connect"
```

If the target differs, stop and inspect your shell configuration. If it matches, move **only** the link `~/.local/bin/dayguild` and directory `~/.local/share/dayguild-connect/` to Trash. Finder’s **Go → Go to Folder** accepts hidden paths. Linux file managers can show hidden files.

For a manual install, remove the dedicated app directory and adjacent helpers you extracted. Keep the enclosing Downloads or Applications folder.

### 3. Verify and choose whether to erase data

Open a new shell. `command -v dayguild` should print nothing. Resolve any remaining copy before removing it. Leave `~/.local/bin` and its PATH entry in place for other software.

The separate `~/.local/share/dayguild.com/` directory contains **all** public-build pairings, local proposals and Studio history for this user. Keep it by default. To erase local state deliberately, review and move only that directory to Trash. Do not delete `~/.codex` or any project directory.
