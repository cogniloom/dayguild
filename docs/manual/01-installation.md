# Installation

## Select a deployment

Choose the installation by **where work executes**. Each Guild is a tenant. A project belongs to a portfolio inside that tenant. An agent is a resource and a profile. The computer that claims an assignment runs the model session.

| Goal | Install | Persistent state |
| --- | --- | --- |
| Plan work or review results | Browser at [app.dayguild.com](https://app.dayguild.com/) | Hosted Guild |
| Use a personal Codex subscription | Dayguild Connect on a computer you control | Pairing and Codex session on that machine |
| Use a separately billed OpenAI API key | **Codex → Run on Dayguild** when available | Hosted credential, fresh execution state per job |
| Work interactively with a local repository | Studio from the Connect bundle | Separate local Studio profile |
| Run a local board | Docker Compose quickstart | Local named volume and matching keys |
| Operate multiple Guilds | Gateway, identity service, storage and TLS proxy | Registry, Guild stores and account directory |

### Before first launch

- Use a private, persistent OS account. Keep the computer awake while taking assignments. Plan for outbound HTTPS to the Dayguild app and OpenAI.
- Choose one install method. An installer adds the short command `dayguild`. A manual archive supplies a launcher and adjacent helpers.
- The four public desktop bundles include Codex CLI 0.179.0. No global installation is needed for the bundled launcher. A source build needs its own compatible engine.
- Check whether unsigned applications may run on managed devices. The Windows and macOS previews are unsigned. Keep platform protections enabled.

### Acceptance criteria

A successful installation resolves the intended executable. A successful pairing shows **Online**. OpenAI sign-in adds **Authorized**. A short Dawn reply verifies model access. Test task automation separately with a disposable assignment and human review enabled.

## Verify the package

Get the archive and its adjacent `.sha256` file from [Dayguild downloads](https://dayguild.com/downloads/). Keep both names unchanged in an empty directory. Check the CPU of the computer that will run Connect.

| Target | Archive | Launcher after extraction |
| --- | --- | --- |
| Windows x64 | `windows-amd64.zip` | `Dayguild Connect.exe` |
| Windows ARM64 | `windows-arm64.zip` | `Dayguild Connect.exe` |
| macOS Apple silicon | `darwin-arm64.zip` | `Dayguild Connect.app` |
| Linux x86-64 | `linux-amd64.tar.gz` | `dayguild-worker` |

### Windows PowerShell

For ARM64 change the first line to `$file = 'windows-arm64.zip'`. Stop on any error or mismatch.

```powershell
$file = 'windows-amd64.zip'
$pin = (Get-Content -Raw -LiteralPath "$file.sha256").Trim().Split(' ')[0]
$actual = (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash
if ($actual -ne $pin) { throw 'Checksum mismatch' }
$actual
```

### macOS Terminal

```sh
shasum -a 256 -c darwin-arm64.zip.sha256
```

### Linux shell

```sh
sha256sum -c linux-amd64.tar.gz.sha256
```

The Unix commands should report `OK`. A matching digest checks the bytes against the published value. It does not establish a trusted publisher independently of the download source.

> The install scripts pin a package digest. When a release changes, download the script again. If a fresh download still differs, keep the previous installation and report the archive name and time. Never launch the mismatched file.

## Install on Windows

**Prerequisites** · Check **Settings → System → About → System type**. Use x64 for Intel or AMD 64-bit machines and ARM64 for ARM-based PCs. Use a fixed local drive and your usual Windows account.

### PowerShell installation

1. Open a regular PowerShell terminal in a new, empty directory. Download and inspect the script.

```powershell
$uri = 'https://dayguild.com/install.ps1'
Invoke-WebRequest -UseBasicParsing -Uri $uri -OutFile .\install.ps1
Get-Content -LiteralPath .\install.ps1
```

2. Run the reviewed script if local policy permits. It detects the architecture and verifies the archive.

```powershell
.\install.ps1
```

3. Open a **new** PowerShell window. Check resolution before starting the program.

```powershell
Get-Command dayguild -All | Select-Object -ExpandProperty Source
dayguild
```

The first result should be the installed command in `%LOCALAPPDATA%\Programs\Dayguild Connect\bin`. If another copy comes first, inspect your user Path. The script adds the bin directory to the user Path and leaves a `.dayguild-install` marker there.

### Manual or managed installation

For a verified ZIP without changing Path, use `.\install.ps1 -DownloadOnly -Architecture arm64` or specify `x64`. Alternatively use the archive directly from Downloads.

Choose **Extract All**. Move the entire extracted folder to a permanent private location. Keep `engine\bin\codex.exe`, the other engine files and the helpers together. Open **Dayguild Connect.exe**. From PowerShell in that directory the equivalent is

```powershell
& ".\Dayguild Connect.exe"
```

Keep the window open until the scheduled task starts. Approve the administrator prompt under the pairing account. If Windows blocks the task, contact your administrator.

## Install on macOS

**Prerequisites** · Apple silicon Mac, a private account and administrator approval for the LaunchDaemon. Check **Apple menu → About This Mac**. The prebuilt package requires Apple silicon. An Intel Mac has no matching public build.

### Bash installation

1. Confirm that Terminal reports `arm64`. If Apple silicon reports `x86_64`, check whether Terminal is running under translation.

```sh
uname -m
```

2. In an empty directory, retrieve and review the script. Press Q to leave the viewer.

```sh
curl -fsS https://dayguild.com/install.sh -o install.sh
less install.sh
```

3. Run as the current user. The installer uses `ditto` to extract the verified ZIP. Inspect the link before launching it.

```sh
bash install.sh
readlink "$HOME/.local/bin/dayguild"
"$HOME/.local/bin/dayguild"
```

The link should end in `Dayguild Connect.app/Contents/MacOS/dayguild-worker` within a versioned directory under `~/.local/share/dayguild-connect/`. Use the full path if your shell cannot resolve `dayguild`.

### Finder installation

Verify `darwin-arm64.zip`. Extract it into an empty folder. Keep the app and the adjacent `.command` helpers together when moving them. Open the app in Finder. For command-line options, use the worker inside the app bundle. For example, after pairing run this from the directory containing the app.

```sh
"./Dayguild Connect.app/Contents/MacOS/dayguild-worker" resume
```

> The preview lacks Developer ID signing and notarization. If macOS prevents opening it, leave Gatekeeper enabled. Use an approved machine or consult your administrator. The browser remains available for board work.

## Install on Linux

**Prerequisites** · An x86-64 system, Bash, curl, tar and either sha256sum or shasum. Run as a regular user with a private home directory. The desktop path uses xdg-open and Zenity. A terminal-only installation can use headless pairing.

### Install the command

1. Start in an empty directory. Confirm `x86_64` or `amd64`. Review the installer before running it.

```bash
uname -m
curl -fsS https://dayguild.com/install.sh -o install.sh
less install.sh
```

2. Run the installer and inspect the new link.

```bash
bash install.sh
readlink "$HOME/.local/bin/dayguild"
export PATH="$HOME/.local/bin:$PATH"
command -v dayguild
```

Expect a target under `~/.local/share/dayguild-connect/release-…/Dayguild Connect/`. The last line should print your own `.local/bin/dayguild` path. To keep it, add the export line once to the relevant shell startup file.

3. For an offline check in a **fresh** profile run `dayguild resume`. The message `No current pairing` is expected before enrollment. Launch `dayguild` to begin pairing or use the headless procedure.

### Install from the archive

Run the following where the archive and checksum are saved. Continue only if the checksum command succeeds.

```bash
sha256sum -c linux-amd64.tar.gz.sha256 &&
  tar -xzf linux-amd64.tar.gz
cd "Dayguild Connect"
./dayguild-worker --headless
```

Keep `codex` and `codex-code-mode-host` beside `dayguild-worker`. Graphical users can open **Start Dayguild Connect** in the extracted folder. Preserve the executable permissions. Linux requires a systemd user session with lingering. Stop the service with `dayguild autostart disable`.

## Pair a computer

Start Connect in the OS account that will run assignments. Keep the terminal or app open until startup is confirmed. Approval starts a service that runs after logout and reboot and allows agents to use tools from a matching local Codex profile. Sign in to Dayguild in the browser. A new request lasts ten minutes.

![Computer authorization with matching-code checkbox and account details](figures/figure-pair.png)

*Figure 1. Check the account and Guild above the digits. The number shown belongs to an expired local test fixture.*

1. Compare **all eight digits** with the code displayed by the local launcher. Verify that you started this request and recognize the target computer.
2. Select the matching-code checkbox. Select **Allow background work on assignments** only if you authorize automatic starts using your account. Choose **Authorize and connect** once.
3. Once Connect confirms the background service is running, you can close SSH. Return to **Codex** for the separate OpenAI device authorization.

**Stop condition** · If the account, Guild or digits differ, choose **Cancel and return to Codex**. Switch accounts or Guilds before making a fresh request. Never send anyone a pairing link, code or screenshot of a live request.

## Authorize OpenAI and verify

A Dayguild pairing permits one runner to process your requests. OpenAI separately authorizes your Codex account. For this path use your own eligible ChatGPT account.

![Codex awaiting authorization with the synthetic device code DEMO-ONLY](figures/figure-device.png)

*Figure 2. Awaiting authorization means that the pairing exists. The device code in this example is synthetic.*

1. In **Codex**, choose **Sign in with ChatGPT**. Review the destination. Enter the short-lived device code on the OpenAI authorization page and complete the sign-in.
2. Return to Dayguild. Choose **Check connection**. Verify that the card shows **Online**, **BYOS · Authorized** and the account connection message. Check the available models.
3. Open **Dawn**. Send a short, non-sensitive test such as “Return the word ready.” A reply consumes provider usage and confirms the full model path.

**Wrong account** · Keep the worker online. Choose **Disconnect**, wait until the connection changes and authorize the intended account. If the device code expired, request a new one. Account policy may restrict device authorization.

**No display** · Run `dayguild connect https://app.dayguild.com --headless` and open the printed URL in a trusted browser on another device. All other checks still apply.
