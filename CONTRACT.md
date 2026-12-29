# Dayguild web contract
Same-origin, GET /guild/me with credentials, no-store. 404 legacy, 401 signed out. POSTs to /guild/* require existing /api/auth/me CSRF via request() and JSON body. On success actions return {ok:true} except where noted. Errors {error:string}. Refresh /guild/me after mutations. While work is pending the visible Guild feed refreshes about every two seconds. User-supplied values must always be escaped.

GET /guild/me returns
```ts
{
 id:string, name:string, owner:boolean, userId:string, accounts:string, ledgerUrl:string,
 guilds:{id:string,name:string}[], members:{id:string,name:string,email:string,role:string}[],
 limits:{portfolios:number,projects:number,guests:number},
 setup:{step:number, answers:string[],question:string, done:boolean},
 assistant:{connected:boolean,online:boolean,mode:string,background:boolean,autoClose:boolean,
  model:string,effort:string,paired:boolean,device?:{url:string,code:string},
  models:{id:string,name:string,efforts:string[],defaultEffort:string,isDefault:boolean}[],rateLimits?:unknown},
 profiles:{resourceId:string,instructions:string,model:string,effort:string}[],
 jobs:{id:string,kind:string,state:string,agentId:string,recordId:string,input:string,text:string,at:string}[],
 runnerReports:{pairing:number,installationHint?:string,platform?:string,version?:string,codexVersion?:string,
  online:boolean,connected:boolean,autonomy:boolean,parallelism:number,recovery?:string,pending?:boolean,
  discoveredAt?:number,features?:unknown}[],
 notifications:{id:string,title:string,body:string,at:string,read:boolean,projectId?:string,recordId?:string,jobId?:string,
  projectName?:string,key?:string,taskTitle?:string,agentName?:string,state?:string}[],
 pushKey:string, pushEnabled:boolean,emailEnabled:boolean
}
```
GET /guild/login?mode=login or signup, or emailed /guild/join?token=... redirects into SSO. Account security uses the Accounts origin. `ledgerUrl` is the optional Rembero origin. The `/dayguild/connect` link starts OAuth with Dayguild as the authority. The separate `/dayguild/notes` flow allows the member to preview one snapshot.
POST /guild/switch {id} then reload, /guild/invite {email}, /guild/remove {id} for owner only, /guild/rename {name} for owner. /api/auth/logout as usual.
POST `/guild/pair` accepts `{mode:"byok"|"byos",apiKey?:string,pairBackground?:boolean}`. A successful manual BYOS pairing returns the worker token once. Provision it through a protected file named by `DAYGUILD_TOKEN_FILE` on the member's worker. The [runner environment](docs/manual/02-connect.md#runner-environment-reference) covers the other settings. Never persist this token in the browser. In BYOK mode the gateway registers the credential with its host pool and does not return the worker token to the browser. A user-supplied API key and a configured host pool are required.

POST /guild/control {action:"login"|"status"|"disconnect"|"unpair"|"discover"}.
POST /guild/config {model:string,effort:string,background:boolean,autoClose:boolean,delegated?:boolean,delegationVersion?:number} explicit opt-in, model/effort may be empty (inherit). /guild/profile {resourceId:string,model:string,effort:string,instructions:string} for Dawn (resourceId "dawn") and any resource with kind agent. /guild/chat {text:string,conversationId?:string,model?:string,effort?:string} requires a connection for runner replies. Explicit project creation can return a saved receipt offline. List jobs ordered newest first, kinds task/chat/status/login/disconnect. states queued/running/done/failed/blocked/review/uncertain/cancelled/answered/handed_off/declined. /guild/job {id,action:"cancel"|"retry"|"approve"}.
POST /guild/setup {step:number,answer:string} draft step is zero based, backend supplies question. Step 0 guild name, 1 goal, 2 adaptive based on goal, 3 first project name, 4 roles comma separated or 'Dawn only', 5 definition of done, 6 review answers + connect Codex (can connect earlier). /guild/setup {step:6,answer:"confirm"} creates initial portfolio, project, agent resources atomically and completes setup, then reload. /guild/setup {step:number,answer:"",back:true} goes back. Allow settings, Codex pairing, chat and invitations outside setup. Don't lock user out when provider unavailable. No auto-creation for existing guilds.
POST /guild/read {id} (empty id marks all), /guild/preferences {emailEnabled:boolean}, /guild/push {endpoint:string,keys:{auth:string,p256dh:string}} or {endpoint:string,remove:true} (PushSubscription.toJSON shape, remove expirationTime).

## Connect 2

The additive response fields are defined in [guild-state.ts](web/src/guild-state.ts). Dawn chats use opaque, member-specific conversation IDs. Send the selected conversationId with every message, or an empty string for a new conversation. A stale selection returns 409. The selected chat includes up to 50 recent exchanges in the jobs response. The browser displays them oldest first. The browser never supplies a Codex thread ID, turn ID, worker lease or RPC method. All browser writes require the signed-in member and CSRF header.

Dawn chat sends the member's message without preloading setup answers, recent project receipts, paused projects or a workspace inventory. Personal runners resume their current conversation. Stateless hosted runners can receive up to four complete preceding exchanges from the same chat within 16 KiB. Explicit goals, answers and opted-in memory still apply.

Updated runners advertise `X-Dayguild-Agent-MCP: 1` on personal and hosted claims. Active chat, private brief and assignment claims, including QA and release review, carry `agentMcp` and an ephemeral `chatMcpToken` for JSON-RPC over `POST /guild/worker/mcp`. Keep the bearer out of prompts, shell sessions, disk and browser state. The original `X-Dayguild-Chat-MCP: 1` negotiation remains chat-only for legacy runners. The endpoint exposes `project_status` plus on-demand `dayguild_tools` discovery and `dayguild_call` for registered reads and permitted writes. Each request requires a valid live lease and current member permissions. Paused projects expose no work items. Recorded progress alone cannot verify external results.

For a writable turn, only `dayguild_call` has `readOnlyHint: false`. Use `dayguild_tools` with an exact name for its `access` and `inputSchema`. Check `workspace_get` and current versions before making requested changes. Project assignments can update authorized work in their own project. Use the existing result and handoff paths to change the live assignment itself. Chat can also manage projects, rules and roles. Independent QA, viewers and read tokens stay read-only. Administrative access, credentials, approvals, job dispatchers and external actions are outside this catalog.

Use `path` and `offset` only on reads. A shared write returns a compact receipt. Identical operation and argument retries within the same job reuse that receipt. Verify the current value separately. Each job has 96 MCP requests per minute and each JSON request is limited to 512 KiB.

A direct, writable Dawn chat can edit the initiating member’s own agent instructions. `agent_profiles_list` returns visible agents and opaque profile versions. `agent_profiles_get` takes `resourceId` and includes instructions. `agent_profiles_save` takes `resourceId`, `version` and `instructions` (up to 12,000 UTF-8 bytes, empty to clear). `agent_profiles_batch` accepts an `updates` array of 1–32 distinct entries with the same fields. A stale version rejects the whole batch. Saves preserve model and effort. A changed Dawn prompt takes effect with fresh model context on the next turn. Assignment and delegated tokens cannot manage private profiles.

On native personal Connect, `personalTools` marks unscoped claims eligible for local Codex capabilities. Only the local worker chooses the profile. Login and logout remain private to the pairing. Hosted or delegated jobs cannot select the desktop profile. Connected services enforce their own permissions. The worker forwards supported, turn-bound MCP prompts to the member. It declines credentials and unsupported approval requests.

| Route | Request and meaning |
| --- | --- |
| POST `/guild/control` | `{"action":"discover"}` queues a bounded capability report on each online, signed-in personal runner. Read `runnerReports` on completion. Hosted runners use `assistant.features`. `assistant.liveSupported` is set by a compatible connected status response. |
| POST `/guild/thread` | Send `action` and the selected conversation's `id`. Choices are `new` (omit ID), `resume`, `rename`, `fork`, `archive`, `unarchive`, `compact`, `goal` and `clearGoal`. Supply `text` for names and goals. `new` clears the current selection. Chats without a persistent runner thread resume locally. Operations on a persistent thread require runner confirmation. |
| POST `/guild/live` | Send the job's `id`, its active `turnRef`, and either `kind="steer"` with `text` or `kind="answer"` with `requestId` and `answers` mapping question IDs to arrays of strings. Only one command can be pending. A conflict requires a fresh read. |
| POST `/guild/decision` | Send a pending decision’s `id`, `version`, `recordVersion` and `answer`. Only the owning member can reply. A reply is bound to the reviewed task version. Use `/guild/hire` for virtual hires. |
| POST `/guild/job` | `{"action":"cancel","id":"…"}` cancels a queued job or revokes the live lease. Late results are rejected. |
| POST `/guild/worker/live` | Worker bearer authentication and JSON containing `id` and `lease`. Returns 204 when idle, otherwise the pending command carrying a new command ID. The worker deduplicates until a progress event acknowledges that ID in `ack`. |
| POST `/guild/worker/event` | Authenticated runner updates include `progress` with bounded `activity` and optional `question`, `features` for discovery, and `thread` for scoped conversation completion. The service validates ownership, current lease and source authorization. |

Treat question labels, tool summaries, output and diffs as untrusted text. Do not copy raw reasoning, local credentials, secret questions or raw App Server messages into the web feed. The local Studio terminal has no network route from Dayguild.

## Connected hosts

Opening Connect on another computer and approving its matching code adds a personal runner to the same membership (up to 32). For manual setup use `POST /guild/pair` with `{"mode":"byos","addRunner":true}`. Omitting the flag retains credential replacement for existing clients. Hosted API keys remain exclusive. Each runner receives its own token and login job. Existing work, conversations and the member’s background preference survive additions. New work can go to any authorized runner. Keep the computer holding a conversation online to continue it. Disconnect and unpair apply to all runners. Unpair revokes every token.

Open **Agents & Codex → Connected hosts** (`#hosts`). A signed-in browser can read `GET /guild/hosts` for the current Guild. The owner sees every active member’s personal Connect installations. Other members see their own. The response includes `guildId`, `userId`, `hosts` and `releases`. Each row includes the member’s display name and ID, a random installation ID, platform, last reported Connect version, last contact in Unix seconds and online status. The online window is 45 seconds. API-key workers are excluded.

A personal worker reports `X-Dayguild-Installation` (32 lowercase hex characters), `X-Dayguild-Platform` (OS and architecture) and `X-Dayguild-Connect-Version` (three numeric components) on an authenticated claim. The ID persists in the local profile. Neither credentials nor lease permissions depend on these fields. Repeated check-ins update the same member, pairing and installation. The server assigns a one-based `pairing` number within each member’s current set of runners. Each member can register up to 256 identities to bound its storage. Each pairing without installation metadata gets a separate row and last contact time. Existing installations acquire a pairing number on their next check-in. Unpairing, replacing the credential or removing the member clears the pairing’s inventory.

The releases map lists archive filenames with versions verified against the package and both adjacent metadata files. For an update, request `GET /guild/download/<archive>?version=<version>` from the same origin. A changed or unavailable version returns 409. The member installs the complete package locally and resumes their pairing when idle. Only a new worker report confirms the change. To roll back, resume the previous verified package with the same profile. No database migration or remote installation command is required.

## Local execution and automatic checks

The paired personal worker advertises one through four slots via `X-Dayguild-Parallelism` and optionally sends `X-Dayguild-Autonomy: 1`. The current values are visible in `assistant.parallelism` and `assistant.autonomy`. Local binding configuration stays on the computer. A pending command approval can show the working directory to the member. A project task additionally needs an `executionAllowed` claim from the gateway. The worker always checks the effective Codex reviewer and filesystem policy before starting local work.

By default, the gateway serializes each project and issues separate leases for independent work. On idle claims Dawn can make a bounded follow-up on an eligible blocked task. Submitted work is retained as a `submitted` attempt. An independent QA turn receives `reviewOnly` and a fresh conversation. Public jobs distinguish `autonomyRole` values `dawn` and `qa`. Without delegation existing human reviews retain their controls. Mandatory approvals, uncertain outcomes and paused projects keep their separate safeguards. See the [Connect guide](cmd/dayguild-worker/README.md) for local controls.

## Assignment status and evidence

Dawn reports `assignmentCounts` by state for current, visible agent assignments on open work. This includes assigned decision cards. The separate `jobCounts` totals include past attempts. A job marked `superseded` remains in history. Open its current assignment to act on it.

When a task is blocked on evidence, the member who started the work can add the missing information in a task comment. Closing a linked prerequisite or recording a referenced decision can also trigger a check. A follow-up requires changed, visible evidence and current permission to work. The runner receives limited excerpts from comments, prerequisites and same-project references. These excerpts cannot grant permission or approve an action.

Each follow-up preserves the prior result and counts toward the same eight-turn budget. A failed or uncertain run requires the evidence described under [automatic recovery](#automatic-recovery-of-interrupted-assignments) before it can retry automatically. Pending questions, required reviews, hiring approvals and uncertain outcomes keep their own controls. A queued task waiting on a usage limit can start once capacity returns.

## Pausing projects

Open a project and choose **Pause project**. Everyone in the workspace sees the same pause state. The project stays in the sidebar with a **Paused** label. Open it and choose **Resume project** to restore its items and decisions.

- `workspace.get` and `bases.list` expose `paused` and a permission hint, `canPause`, for projects. Use the current project schema and version with `bases.save` and an explicit `paused` boolean. Omitting it preserves the prior state. Changing it requires write access to that project.
- Pausing hides that project's records, archived work, saved views, linked activity and decisions. It preserves assignments, recorded answers and dependencies. Separate projects retain their own state.
- Active records with an authorized suspended predecessor report `pausedPrerequisite: true`. Paused links do not consume capacity or block the current schedule. A suspended prerequisite may still be essential. Agents should use an independent alternative when safe or defer the affected work. New links to paused work are rejected. Cycle checks include all retained links.
- Queued work waits. A paused project cannot accept new worker results. Check interrupted runs before explicitly retrying them after resume. Work that has already reached an external service may still have effects. Existing deadlines and permission checks still apply.

## Background task escalation

The worker receives `authorizedRecipients` for the current assignment and an optional `coordinator` key pointing to Dawn. The worker must use a structured `handoff` outcome to transfer work to another existing agent. The server verifies the offered agent, membership, task version and handoff history. Never reuse a previous turn's recipient number.

For a new background question, supply three lines in each live question string or at the start of a blocked result. The following example illustrates the field format.

```text
Tried: The shared calendar has two free dates and the brief gives no preference.
Only you: Your private travel schedule determines which date you can attend.
Question: Which date can you attend?
```

Use the native options array for a live request. A blocked result may append labeled choices. The service keeps routine routing requests internal and allows at most one correction per assignment within the existing turn budget. A live correction needs an acknowledged interrupt and a confirmed stop. An uncertain stop never starts another turn. No correction records an answer or expands permissions. Direct member chats and required completion reviews have independent controls.

## Giving Dawn a goal

A signed-in owner with a fresh, empty Guild can send `{"quick":{"guildId":"…","version":1,"goal":"…","projectName":"…"}}` to `POST /guild/setup`. Use the current `setup.version`. The project name is optional and defaults to the first line. The goal can contain up to 1,800 UTF-8 bytes. The first project and a shared task assigned to Dawn are created together. A stale or repeated submission cannot duplicate the task. This does not enable background work, delegation, hiring or memory sharing. The step-by-step setup remains available, including for saved drafts.

On Dawn, **Assign to Dawn** uses the normal `records.save` operation. It requires a writable, active project with a task type, a to-do status and no additional required fields. When several projects qualify the member chooses one. A longer goal is retained in the task description.

## Delegating reviews and fixes

**Codex → My Codex defaults → Let Dawn handle reviews and fixes** is off by default for each member in each Guild. Send `delegated` with the current `assistant.delegationVersion` to `POST /guild/config`. Existing clients cannot opt in implicitly. Consent requires a paired personal connection and background work. Enabling delegation clears legacy automatic closure. A disconnected account or withdrawn background grant revokes delegation. A stale release or QA result cannot use a later grant.

An autonomous Connect runner can check existing and new single-agent tasks under the same member's permissions, workspace and eight-turn budget. A fresh Dawn pass can investigate a previously coordinated blocker. Routine questions and failed checks go to Dawn for remediation. Handoffs to Dawn keep the specialist assigned. QA receives a fresh read-only context. Only an independently verified result can close the task automatically in this mode. A pending check can return `block` with `{"pendingCheck":"CI run 4711 awaiting tests"}` in its text. Dayguild delays two checks by two and ten minutes, subject to the remaining turns. It never uses this signal to repeat an external operation.

For a deployment explicitly requested in the task, an agent can return `block` with `proposeDeployment` in the text JSON. The plan includes `request` copied from the title or description, a `target` named there, an immutable `revision`, CI `evidence` and a `rollback` plan. A read-only `releaseReview` checks the task's intent, permissions, actual artifacts and rollback path. Only a structured `approveDeployment` result carrying that plan ID and evidence can dispatch a separate `release` turn. The operator checks existing effects first. Success goes to independent QA. An interrupted or uncertain release requires reconciliation. This is Dayguild's internal approval workflow. CI and provider controls still enforce external access. Agents evaluate the meaning of the request and the validity of the evidence. There is no new provider credential or command override.

If the owner also enables **Virtual hiring**, eligible current proposals and new Dawn proposals can be approved under that delegation. Existing specialist matching, hiring version, current grants, task version and handoff limits still apply. The private decision records the delegated hire and the trail permits at most one new virtual specialist per assignment.

Give the goal, the verified facts, the practical effect and any uncertainty in plain English. For a dependency, put `Next step`, `Context`, `Tried` and `Only you` on separate lines. For a decision keep the three required lines. Use the existing single private reconsideration when a delegated blocker lacks a useful explanation. Keep technical evidence below the summary. A member can request a private, read-only recheck of an unclear request using the current task and job versions. This never grants access or shares a comment.

For an unavoidable member request, include `Recommendation: …` with a concrete reason and optionally `Suggested reply: …` as single lines after the question or dependency explanation. These project to `recommendation` and `suggestedReply`. The user can submit or edit the reply. A suggestion never records an answer or approval on its own. A live single choice can be labelled `(recommended)` and keeps its exact native option.

The delegated home screen can offer one editable private reply or shared task comment. Its audience and job, task and consent versions are pinned while the member edits. A successful send can reveal another unchanged request. It cannot answer that request. Ctrl or Command with Enter sends a prepared reply. Command approvals and hiring decisions keep their own controls. `GET /guild/me` reports `autonomousRunner` across connected computers so the last worker to poll cannot incorrectly signal that delegation is paused.

Older single questions asking for routine build evidence or review of completed work can return to Dawn for investigation when delegation is on and an eligible runner is available. The member has given no answer to the old question. Explicit access requests, unresolved external approvals, ambiguous questions and exhausted attempts stay with the member. The inbox and queued deliveries check that a review is still actionable for the same job version.

**Report a mistake** sends `POST /guild/job` with `action: "correct"`, completed job `id`, `version`, current `recordVersion` and up to 1,000 characters in `text`. The member must have a current completed single-agent receipt, unchanged task, allowed reopen transition and active background connection. The transaction reopens the task and saves private feedback. A new assignment checks the defect and adds a regression check. The private row retains 64 recent reports. Each task receives up to six applicable, visible project reports, prioritizing the current issue. They are untrusted context, never authorization. `action: "forget"` with lesson `id` and `version` removes it from future prompts. These lessons stay in Dayguild, independent of the member's Rembero snapshot.

### Connect tool parity

The member’s Notifications view combines current questions and blocked tasks with scoped notices. Reading a notice never answers, approves or retries work. The server projects labels and short outcomes only for still-visible assignments and results, with the current job and task checked before linking. Successful tasks are quiet receipts. Routine chat completions and generic old alerts without a reliable link stay out of the feed. Keep email and push generic.

Personal runner reports are scoped to the authenticated pairing. A short installation hint is a display label. Connect’s version and its bundled Codex version are separate from a standalone Codex installation. Discovery timestamps are Unix seconds. When `countsReported` is true use `enabledSkills`, `enabledHooks`, `enabledPlugins` and `callableApps` (omitted zero counts), subject to discovery warnings. Names are a limited preview. Older reports without totals only establish what was listed. An earlier discovery request can refresh once on an idle, connected runner after an upgrade. Never transfer tool names to another installation. Guild defaults are shared. Execution permissions, sign-in and health are per runner.

Connect 2.4 uses a common Codex app-server startup path for inference turns. Every new role should inherit the account's enabled tools, apps, MCP servers, skills, plugins and trusted hooks. Permissions come from the current pairing and local execution grant. Personal desktop profiles require a matching account and workspace. API workers and token-scoped work use their own authorized environment. Running a trusted hook may invoke a local program and pass it task context. `tools status` and runner discovery report availability without disclosing hook commands or paths.

Keep the Dayguild lease out of process arguments and environment, hooks, model input and persistent configuration. Send the scoped HTTP header over app-server stdio for each thread start or resume. New turn types must cover tool availability, read and write authority, credential isolation and lease expiry. The isolated `TestNativeAgentMCP` fixture uses the bundled Codex executable and local model responses.

## Virtual hiring

Only a current Dawn task may propose a specialist. First exhaust authorized handoffs and other safe ways to finish. If a role is missing, return the existing `block` outcome with a single JSON object encoded in `text`, such as `{"proposeSpecialist":{"name":"Nia","role":"Accessibility auditor","reason":"The remaining keyboard audit requires expertise missing from the team."}}`. An offered specialist with a matching role or skill takes precedence. Free text, ordinary replies and task completion settings can never authorize a hire.

Virtual hiring is off by default for each owner in each Guild. Under **Agent profiles → Virtual hiring**, the owner can allow Dawn to propose a missing role on the owner's background assignments, including tasks another specialist hands to Dawn. Read `hiringEnabled` and `hiringVersion` from `GET /guild/me`. Save `{enabled, version}` to `POST /guild/hiring` using the current settings version. Turning hiring off invalidates pending proposals.

Without delegation each proposal appears in **Decisions** with a `hire` object containing `name`, `role` and `reason`. Send the current decision's `id`, `version` and `recordVersion` to `POST /guild/hire` with `action` set to the owner's explicit choice of `approve` or `decline`. **Approve & assign** creates one shared virtual agent and assigns the task to it. Work follows the owner's runner and background settings. Approval grants no additional access. **Decline** leaves the task paused with Dawn.

## Required human approval

An interactive execution claim for a paired personal task can advertise `humanApproval`. Connect negotiates Codex `experimentalApi` and `requiredHumanApproval` only for these tasks, excluding read-only QA. Automatic review remains enabled. Only a native command approval of kind `humanCommand` can open a dedicated card. An ordinary denial never becomes an approval request.

The signed-in owner sees the proposed command, working directory, optional environment and reason in Decisions. The browser sends `kind: "approval"` to `POST /guild/live` with the current job ID, turn reference, fresh request ID and exactly one `answers.command` value, either `Approve once` or `Decline`. The worker answers only the corresponding live RPC with accept or decline. Session grants, policy changes, free text and automatic answers are unavailable. Acknowledgement confirms delivery, not execution. Only the generic question and choice go into answer history. Worker interruption or expiry cannot grant approval. Other projects may continue in the remaining slots.

## Automatic recovery of interrupted assignments

Updated personal Connect advertises `X-Dayguild-Recovery` with `ready` or `unavailable` on autonomous execution claims. An unavailable runtime pauses new leases until the paired worker is healthy. A claim can return a batch of up to eight `receiptChecks` without a lease. Only the authenticated worker returns the same job, version, thread and turn identifiers plus a verdict to `POST /guild/worker/recovery`. Native logs stay on the paired computer.

The gateway can retry a confirmed startup failure before a model turn, a local record in which every tool attempt failed to launch the code-mode helper, or an interrupted turn with no tools or assistant output. Missing heartbeats after startup, model text, mixed results and incomplete records cannot authorize replay. A prior handoff or Dawn pass retains its role. Every new attempt rechecks assignment, owner, permissions, background access, memory, project state and capacity. Human command approvals and hiring decisions remain separate.

The original attempt remains in history. Replacement attempts receive a fresh thread and lease, with delays of 30 seconds, two minutes and ten minutes, subject to the existing eight-turn budget. Dawn shows recovery progress, holds, limits and uncertain outcomes. Use **Stop automatic recovery** on a pending attempt to cancel the retry. Only current, eligible assignments can run again.

## Member attention and managed source folders

`GET /guild/me` includes the signed-in member's current `attention` assignments independently of the recent history window. Only current, visible and actionable tasks qualify. Decisions, active automatic retries and paused projects have separate controls. For a guarded `POST /guild/job` approval or retry, include `id`, `version` and `recordVersion`. For an eligible evidence wait, send the same three values under `attention` in a tracked `comments.create` request with the record ID and at most 480 characters of new shared context. Each record gets its own receipt. A stale selection must fail before posting.

Needs you ranks likely shared fixes and groups evidence requests by project and the type of missing information. The suggestions and editable reply templates are local, cost no model turns and cannot put private reports into shared comments. Use **Show all project updates** to combine different request types in a project. Select recipients, replace the bracketed information or write your own update, then confirm a multi-issue send. Expanding a task shows the original report. Review and retry stay separate, per-task actions.

**Ask Dawn** requests one optional private brief. After confirmation, the member session sends `POST /guild/job` with `action: "prepare"` and `targets`, an array of 1–12 distinct current `{id, version, recordVersion}` objects in one project. This consumes Codex allowance on the paired runner. The response includes `jobId`. Each covered attention item can expose the latest `brief: {id, state, text}` while its inputs remain current. A brief is a fresh, noninteractive chat turn with bounded excerpts of the visible issues, reports and recent issue comments. It can investigate through connected tools. Its Dayguild lease is read-only. It uses chat scratch space where locally enabled, never joins a conversation, changes assignments, retries a run, approves work or spends an assignment turn. Changed input or lost access invalidates the whole brief. Existing Connect workers use the usual chat claim and result protocol.

With **Let Dawn handle reviews and fixes** enabled, an idle autonomous personal worker with agent tools and recovery ready can prepare a private check of existing evidence waits and interrupted tasks. Up to 12 items in the same project share a single check. Each check uses the member’s Codex allowance, with a maximum of eight automatic checks per rolling 24 hours. An unchanged assignment version is checked once, including failures. The read-only check keeps the original outcome and cannot resume, approve or close a task. Withdrawing delegation ends an active automatic check. A new task version, changed evidence or lost access invalidates the report. Dawn shows current reports by project with links to their tasks.

After a completed automatic report, independent QA can use one additional read-only Codex turn for the group, up to eight such turns per rolling 24 hours. An attempt consumes the group slot even if cancelled. Only assignments with the same active delegation, installation, current evidence and room for a QA receipt qualify. A new review uses the original requirements without the investigator’s conclusions. A complete, version-matched result must attest to every criterion, cite a concrete receipt or URL and include completed lookup activity. The worker evaluates the evidence. The gateway checks the result structure, permissions and activity, without fetching or proving the cited artifact itself. A verified task closes with a separate QA receipt counting one assignment turn. The original run stays intact. A closure by this route cannot start a writable evidence follow-up. Waiting findings stay private and equal actions within a project share one entry. No finding counts as the member’s reply or permission to replay an operation.

The dispatcher can use spare slots for missed assignments or independent QA when another project is busy. A scheduled future check does not reserve a workspace. Ordinary account operations still drain active work first. Linked tasks receive the current source label and isolation mode as private, untrusted context for revision checks. Neither value grants access. A confirmed new workspace link can resume eligible requests to mount or provide the checkout, as well as reports of missing source files.

Connect 2.2 reports approved source labels and opaque identifiers through `POST /guild/worker/workspaces`. The member reads the catalog and chooses a project link through `GET` and `POST /guild/workspaces`. The POST includes the installation ID, project ID, source ID and expected isolation mode. To unlink, send an empty source ID and the prior source ID as `expectedSourceId`. The worker confirms the selected mapping before any managed lease. An offline, stale or mismatched installation cannot take that work. Catalog reports exclude local paths, credentials and Git remote URLs. The member's explicit link can start a fresh follow-up for eligible source blockers once confirmed. No approval or previous thread is transferred.

With `X-Dayguild-Workspaces: 1` and `X-Dayguild-Isolation: 1` the gateway and worker permit concurrent tasks on different issues of a confirmed, isolated source. Existing checks on threads, execution permission, quotas and account operations still apply. The linked installation, source and mode stay fixed for continuations, QA and handoffs. The [Connect guide](cmd/dayguild-worker/README.md) covers setup and checkout lifetime.

## Project reviewers and published results

A Guild owner can include `projectId` and optional `sourceAccess` in `POST /guild/invite`. Omitting both preserves the existing whole-Guild invitation. Explicit empty scopes are invalid. The registry binds the project before a local session is created. Reviewer sessions use a restricted projection from `/guild/me`, `GET /guild/reviewer/issues` with optional `recordId`, and CSRF-protected `POST /guild/reviewer/create` and `/guild/reviewer/comment`. Reviewers cannot use the general workspace or command endpoints. Existing active members keep their scope. A removed member must accept a fresh invitation.

Authenticated browser sessions use `POST /guild/results/{list,open,preferences,review,configure,accept,revoke}`. Review writes pin a revision ID and optimistic version. Only owners may configure, accept or revoke. The separate `POST /guild/results/verify` callback accepts a signed read or expiration proof with the Guild ID. Only a 204 authorizes the operation. Route responses never carry the media body.

Connect 2.3 can receive `publishResults` on a managed owner task. A separate local grant pins the allowed external origin. The paired installation reserves under the live task lease at `POST /guild/worker/results` and uses the returned ticket for check, start, finish or fail. Only matching storage receipts after successful task completion publish the immutable file set. Agent tools cannot approve a revision or promote a build. See [reviewer setup](docs/project-results.md) and [publisher contract](docs/publisher.md).
