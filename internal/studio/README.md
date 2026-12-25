# Dayguild Studio

Open **Open Dayguild Studio.cmd** on Windows or **Open Dayguild Studio.command** on macOS, or run `./"Open Dayguild Studio.sh"` in the extracted Linux folder from a terminal. With a standalone installation use `dayguild-worker studio`. Studio is a foreground client of a local Codex App Server subprocess. The two processes communicate over pipes. Studio opens no HTTP service, accepts no worker jobs and sends no Studio data to Dayguild. Signing in, model inference, MCP servers, apps and plugins can contact their own providers.

## First conversation

1. Enter `login`. Review the request and enter `confirm` followed by the random code shown for that request. Open the displayed OpenAI device page yourself. Enter the **different, private device code** there. Never send either code to a person, agent or chat. Use `cancel-login` to stop waiting.
2. Enter `account` to check sign-in and `models` to inspect available models. Choose `model <id>`, then `effort <level>` from the listed options for that model. Use `personality friendly`, `personality pragmatic` or `personality none` for the next turns. Enter a setting without a value to clear it. Changing models clears the effort override.
3. Enter `project /absolute/path/to/repo` for read-only work, or explicitly choose `project-write /absolute/path/to/repo` for workspace edits. On Windows you can enter `project C:\Projects\My App` without quotes. Use a local drive and full directory names. Confirm the directory. Only select projects whose local instructions, tools and integrations you trust. Without a project, Studio uses its own private working directory.
4. Enter `new`, confirm, then `send Summarize the project layout` and confirm. Use `steer <message>` during an active turn. Use `interrupt` and confirm to stop it. `review` starts a review of uncommitted changes.
5. Enter `quit` to close the child. In a later Studio session, choose the project again, enter `threads`, then `resume <id>`. Use `history` for the latest ten turns and `status` for the active selection.

Codex owns the persistent conversation history and device sign-in inside Studio's dedicated home. Let Connect create a fresh Studio directory on first run. For downloads from dayguild.com, Windows uses a private access control list in `%LOCALAPPDATA%\Dayguild.com\studio`. Linux and macOS use `~/.local/share/dayguild.com/studio` with mode 0700. Studio excludes the caller's home, API environment variables, desktop plugin registration and ordinary worker profile from the child environment. This separation is a profile boundary. Codex and any locally installed extensions still run as your operating system user. The Codex sandbox and external service policies also apply.

## Find a feature

| Command | Effect |
| --- | --- |
| `palette`, `find goal` | Browse stable client methods grouped by namespace, optionally filtered |
| `help thread/read`, `template turn/start` | See required and optional fields, types and starter JSON |
| `schema ReviewTarget` | Inspect a nested named type |
| `rename <name>`, `fork`, `compact` | Manage the active thread. Compaction may consume usage |
| `goal`, `goal <objective>`, `clear-goal` | Inspect, save a paused goal or remove it |
| `thread <id>`, `sections` | Inspect a conversation or its organization |
| `skills`, `hooks`, `plugins`, `installed`, `plugin <name>` | Inspect available tools and extensions |
| `apps`, `app <id>`, `mcp` | Inspect app metadata, tools and MCP server status |
| `config`, `profiles`, `providers`, `features`, `limits`, `usage` | Inspect the local Codex setup and account capabilities |
| `events [filter]`, `requests [filter]` | Browse notifications and incoming server requests |
| `watch on`, `watch off` | Toggle additional redacted progress, tool and command output |
| `pending`, `cancel` | Inspect outstanding server requests or discard the current unsent action |
| `logout` | End the private Studio sign-in after confirmation |

Use `call <method> <JSON>` for method-specific controls. Replace placeholders before submitting. Studio checks method names, top-level fields, required parameters and local restrictions. Codex handles full type and capability validation. Availability depends on the pinned version, account, installed integrations and operating system. For example, Windows-only methods are discoverable on Linux and macOS but cannot set up a Windows sandbox there.

```text
call thread/list {"limit":5,"archived":false}
call thread/goal/get {"threadId":"<thread-id>"}
call model/list {"limit":10}
call mcpServerStatus/list {"detail":"full"}
call plugin/read {"pluginName":"<plugin-name>"}
```

## Interactive requests

Each server prompt has a local number. Read the underlying request before responding. Studio never accepts a prompt automatically. Outgoing changes, model turns and affirmative replies require a separate single-use confirmation. If you have an unrelated staged action, enter `cancel` first.

- `allow 2` proposes a one-time command or file approval. `deny 2` declines it. Studio does not offer persistent approvals or permission expansion.
- `reply 3 {"destination":["Local"]}` answers a structured question whose ID is `destination`. Supply each requested ID with an array of answers.
- `reply 4 {"format":"markdown"}` supplies an MCP form response or a manually prepared structured tool result. Studio executes no dynamic tool on the caller's behalf. URL elicitations can be declined.

Terminal output is untrusted. Device sign-in is the only supported account login variant. Do not paste credentials or secrets into the terminal. Terminal input can be visible, and content filtering cannot identify every arbitrary secret. Studio suppresses private reasoning events, common credential fields and control sequences. Output is bounded and model deltas are streamed by complete line to reduce partial-secret exposure. Use small pages for long responses.

The catalog includes all pinned methods. Studio owns initialization, blocks unsandboxed thread shell commands and Guardian overrides, and restricts policy overrides, credential-bearing variants, configuration changes, experimental features, file paths and network approvals. It refuses external token refresh, attestation and secret-input requests. Server-side approval policies and project trust still apply to normal tools. Studio adds no privilege elevation.

## Regenerate and verify offline

The embedded catalog comes from Codex CLI 0.179.0 stable schema generation. It contains 110 client requests, 10 server requests and 88 notifications. The app builds from the checked-in compressed manifest using only the Go standard library. The generator needs the local pinned Codex executable and the Go toolchain. Run in this directory.

```sh
export STUDIO_CODEX=/absolute/path/to/codex
scratch=$(mktemp -d)
mkdir -m 700 "$scratch/home" "$scratch/codex"
export STUDIO_SCHEMA="$scratch/schema"
env -i HOME="$scratch/home" CODEX_HOME="$scratch/codex" PATH=/usr/bin:/bin "$STUDIO_CODEX" app-server generate-json-schema --out "$STUDIO_SCHEMA"
go generate .
go test -race -count=1 ./...
```

With `STUDIO_SCHEMA`, tests compare every method, parameter schema and named definition to the source files. With `STUDIO_CODEX`, an additional test starts a new private signed-out process for read-only account, thread, model, skill and MCP inspection. It never uses an existing login. Plain `go test ./...` runs the offline mock tests and pinned count checks.
