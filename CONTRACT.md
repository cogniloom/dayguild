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
 notifications:{id:string,title:string,body:string,at:string,read:boolean}[],
 pushKey:string, pushEnabled:boolean,emailEnabled:boolean
}
```
GET /guild/login?mode=login or signup, or emailed /guild/join?token=... redirects into SSO. Account security uses the Accounts origin. `ledgerUrl` is the optional Rembero origin. The `/dayguild/connect` link starts OAuth with Dayguild as the authority. The separate `/dayguild/notes` flow allows the member to preview one snapshot.
POST /guild/switch {id} then reload, /guild/invite {email}, /guild/remove {id} for owner only, /guild/rename {name} for owner. /api/auth/logout as usual.
POST `/guild/pair` accepts `{mode:"byok"|"byos",apiKey?:string}`. A successful manual BYOS pairing returns the worker token once. Provision it through a protected file named by `DAYGUILD_TOKEN_FILE` on the member's worker. The [runner environment](docs/manual/02-connect.md#runner-environment-reference) covers the other settings. Never persist this token in the browser. In BYOK mode the gateway registers the credential with its host pool and does not return the worker token to the browser. A user-supplied API key and a configured host pool are required.

POST /guild/control {action:"login"|"status"|"disconnect"|"unpair"|"discover"}.
POST /guild/config {model:string,effort:string,background:boolean,autoClose:boolean} explicit opt-in, model/effort may be empty (inherit). /guild/profile {resourceId:string,model:string,effort:string,instructions:string} for Dawn (resourceId "dawn") and any resource with kind agent. /guild/chat {text:string,model?:string,effort?:string} requires connected, list jobs ordered newest first, kinds task/chat/status/login/disconnect. states queued/running/done/failed/blocked/review/uncertain/cancelled/answered/handed_off/declined. /guild/job {id,action:"cancel"|"retry"|"approve"}.
POST /guild/setup {step:number,answer:string} draft step is zero based, backend supplies question. Step 0 guild name, 1 goal, 2 adaptive based on goal, 3 first project name, 4 roles comma separated or 'Dawn only', 5 definition of done, 6 review answers + connect Codex (can connect earlier). /guild/setup {step:6,answer:"confirm"} creates initial portfolio, project, agent resources atomically and completes setup, then reload. /guild/setup {step:number,answer:"",back:true} goes back. Allow settings, Codex pairing, chat and invitations outside setup. Don't lock user out when provider unavailable. No auto-creation for existing guilds.
POST /guild/read {id} (empty id marks all), /guild/preferences {emailEnabled:boolean}, /guild/push {endpoint:string,keys:{auth:string,p256dh:string}} or {endpoint:string,remove:true} (PushSubscription.toJSON shape, remove expirationTime).

## Connect 2

The additive response fields are defined in [guild-state.ts](web/src/guild-state.ts). Personal chat threads use opaque conversation IDs. The browser never supplies a Codex thread ID, turn ID, worker lease or RPC method. All browser writes require the signed-in member and CSRF header.

| Route | Request and meaning |
| --- | --- |
| POST `/guild/control` | `{"action":"discover"}` queues a bounded capability report. Read `assistant.features` on completion. `assistant.liveSupported` is set by a compatible connected status response. |
| POST `/guild/thread` | Send `action` and the selected conversation's `id`. Choices are `new` (omit ID), `resume`, `rename`, `fork`, `archive`, `unarchive`, `compact`, `goal` and `clearGoal`. Supply `text` for names and goals. `new` clears the current selection. Other changes apply after runner confirmation. |
| POST `/guild/live` | Send the job's `id`, its active `turnRef`, and either `kind="steer"` with `text` or `kind="answer"` with `requestId` and `answers` mapping question IDs to arrays of strings. Only one command can be pending. A conflict requires a fresh read. |
| POST `/guild/decision` | Send a pending decision’s `id`, `version`, `recordVersion` and `answer`. Only the owning member can reply. A reply is bound to the reviewed task version. Use `/guild/hire` for virtual hires. |
| POST `/guild/job` | `{"action":"cancel","id":"…"}` cancels a queued job or revokes the live lease. Late results are rejected. |
| POST `/guild/worker/live` | Worker bearer authentication and JSON containing `id` and `lease`. Returns 204 when idle, otherwise the pending command carrying a new command ID. The worker deduplicates until a progress event acknowledges that ID in `ack`. |
| POST `/guild/worker/event` | Authenticated runner updates include `progress` with bounded `activity` and optional `question`, `features` for discovery, and `thread` for scoped conversation completion. The service validates ownership, current lease and source authorization. |

Treat question labels, tool summaries, output and diffs as untrusted text. Do not copy raw reasoning, local credentials, secret questions or raw App Server messages into the web feed. The local Studio terminal has no network route from Dayguild.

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

## Virtual hiring

Only a current Dawn task may propose a specialist. First exhaust authorized handoffs and other safe ways to finish. If a role is missing, return the existing `block` outcome with a single JSON object encoded in `text`, such as `{"proposeSpecialist":{"name":"Nia","role":"Accessibility auditor","reason":"The remaining keyboard audit requires expertise missing from the team."}}`. An offered specialist with a matching role or skill takes precedence. Free text, ordinary replies and task completion settings can never authorize a hire.

Virtual hiring is off by default for each owner in each Guild. Under **Agent profiles → Virtual hiring**, the owner can allow Dawn to propose a missing role on the owner's background assignments, including tasks another specialist hands to Dawn. Read `hiringEnabled` and `hiringVersion` from `GET /guild/me`. Save `{enabled, version}` to `POST /guild/hiring` using the current settings version. Turning hiring off invalidates pending proposals.

Each proposal appears in **Decisions** with a `hire` object containing `name`, `role` and `reason`. Send the current decision's `id`, `version` and `recordVersion` to `POST /guild/hire` with `action` set to the owner's explicit choice of `approve` or `decline`. **Approve & assign** creates one shared virtual agent and assigns the task to it. Work follows the owner's runner and background settings. Approval grants no additional access. **Decline** leaves the task paused with Dawn.
