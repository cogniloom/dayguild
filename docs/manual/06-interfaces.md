# Interfaces and execution

## System boundaries

![Personal runner architecture showing the browser, gateway, private worker and OpenAI](figures/topology.svg)

*Diagram 1. The personal runner initiates the connection. The app can signal a waiting claim without opening an inbound port on the computer.*

### Where to investigate

| Evidence | Owner |
| --- | --- |
| Identity, sign-in or invitation | Accounts and the Guild gateway |
| Board permissions, assignment and job state | The active Guild store |
| Local startup or pairing | Connect under the signed-in OS account |
| Model catalog, device sign-in or quota | The Codex account selected on that runner |
| Interactive local repository work | Studio’s separate local profile |

The hosted API-key path uses a separately operated pool instead of the personal computer. It receives a key for the authorized job, uses ephemeral state and does not resume personal Codex threads. The shipped host supervisor defaults to one execution slot and permits up to four.

## Assignment delivery and leases

![Claim, notification, job and progress sequence](figures/sequence.svg)

*Diagram 2. A wake signal tells the gateway to check persisted work again. The signal carries no task prompt.*

1. Adding a new agent assignee to an open record creates a job owned by the active member making the change. The job records the resource, task version and source authorization. A closed record or unchanged assignee does not start a fresh job.
2. Connect holds a claim request using `Prefer: wait=25`. The gateway registers the waiter before testing the queue. It releases the store while waiting. A matching notification triggers a new claim check. An empty wait returns HTTP 204.
3. By default, each owner has one running claim. With local execution enabled, a personal worker can run up to four projects in parallel. Tasks in the same project run in sequence. Non-task requests precede tasks. The gateway checks permissions, version, account settings and applicable usage limits. The worker starts an isolated App Server process for a claim.
4. The worker sends a heartbeat every 10 seconds. An accepted event refreshes the 45-second lease. The worker timeout is 15 minutes. The gateway deadline is 920 seconds from claim.

If the worker goes offline before claiming, pending work can wait. If it disappears mid-claim, a later check can mark the run **uncertain**. With autonomous execution enabled, Connect can check local records for a failure before tool execution. Inspect previous output before a manual retry.

## Job state transitions

| State | Meaning and permitted operator action |
| --- | --- |
| `queued` | Waiting to claim. Check the owning member’s device and earlier runs. Cancel if no longer needed. |
| `running` | Active lease. Provide requested input, steer a supported turn or interrupt. Waiting for you is a view of this state. |
| `review` | Result awaits human acceptance. Check criteria, current assignees and workflow before approving. |
| `done` | Completed. For a task, verify the comment, completed status and progress. |
| `handed_off` | Assignee replaced. Inspect the new recipient. Another eligible agent can get a new job. |
| `blocked` | Missing authority, configuration, input or valid continuation. Fix the specific cause. |
| `failed` | Execution failed. Read the user-facing error and check connectivity and provider capacity. |
| `uncertain` | Completion cannot be confirmed. Reconcile results before any retry. |
| `cancelled` | No further results accepted for the cancelled lease. A stopped provider turn may have consumed usage. |

### Task outcome rules

- **Continue** checkpoints text and requeues the job. At the eighth turn a further continuation is blocked.
- **Handoff** requires a permitted, active recipient outside the current assignees and prior trail. An existing six-entry trail cannot grow. Equipment is ineligible.
- **Complete** can require review when automatic closing is disabled, multiple assignees are involved or no status has category `done`. Successful closure sets progress to 100 and writes the result comment.
- **Block** leaves the task for intervention. A proposed local edit is reviewed on the runner.

Closing a task or removing its agent can cancel live work. A retry applies to a blocked, failed, uncertain or cancelled chat or task. Check the current version and answer any open question first.

## Browser and worker HTTP contracts

These are version-specific internal interfaces. For external clients prefer the supported authenticated API or MCP integration. Keep session, pairing and worker credentials separate.

### Signed-in browser

Read `GET /api/auth/me` to initialize the client. A Guild write requires a valid session, the exact app Origin, JSON content and the matching `X-CSRF-Token`. Refresh `GET /guild/me` after success. An unauthenticated Guild request can return 401. On a standalone board the Guild route can be absent.

| Route | Request or result |
| --- | --- |
| `GET /guild/me` | Active tenant, membership, setup, assistant status, personal jobs, notifications and profiles |
| `GET /guild/hosts` | Personal installations and available releases for the member or, for the owner, the whole Guild |
| `POST /guild/config` | `model`, `effort`, `background` and `autoClose` for this member |
| `POST /guild/profile` | `resourceId`, `instructions`, `model` and `effort` for the selected agent |
| `POST /guild/control` | `action` is login, status, disconnect, unpair or discover |
| `POST /guild/job` | Job `id` and `action` for retry, cancel or approve |
| `POST /guild/live` | Job `id`, current `turnRef` and steer text or a structured answer. Refresh after conflicts. |

### Runner only

The following POST routes under `/guild/worker/` require the paired worker’s bearer credential. UI clients never supply a lease or raw App Server method.

| Suffix | Behavior |
| --- | --- |
| `claim` | Send mode, optionally long poll. HTTP 200 returns a job ID and lease or up to eight `receiptChecks` without a lease. HTTP 204 indicates no work. |
| `recovery` | Return the verdict for each requested check with the matching job, version, thread and turn. Logs stay on the paired computer. A successful response is HTTP 204. |
| `live` | Submit job ID and lease. A pending control has a command ID. Acknowledge it with `ack` on a progress event. |
| `event` | Submit ID, lease and typed event. The gateway verifies ownership, active lease, deadline and actor. Rejected results require reconciliation. |

## Tracked writes and receipts

For operations such as `bases.create`, `records.save` and `records.import` the browser wraps the command in `POST /api/v1/commands/requests.execute`. The client generates a new UUID once for each intended change and freezes the arguments.

### Example request

The sample below creates a project. It is a request body, not a read-only check. Test it only in a disposable workspace. Generate a fresh request ID for each independent creation.

```json
{
  "requestId": "8ae81bd2-cd12-4ca7-8ef2-6f96722a972b",
  "operation": "bases.create",
  "arguments": {
    "name": "Launch pilot",
    "kind": "project",
    "prefix": "PIL"
  }
}
```

| Response field | Required interpretation |
| --- | --- |
| `receipt.id` | Nonempty operation receipt. Retain with the request ID for reconciliation. |
| `result` | The operation’s result. Read the new record or base ID from the returned object when applicable. |
| `replayed` | Boolean reporting whether a previous execution was replayed. |
| `resultState` | The browser accepts `committed` or `current`. Re-read current data before a later update. |

### Lost response

The web client permits one retry for transport failure or HTTP 502, 503 or 504 while the login generation remains unchanged and the request has not been aborted. It reuses the same envelope. A new request ID could duplicate work.

If the receipt is incomplete, the session changes or the second response is lost, inspect **Operation history** in the original workspace. Check the intended record before resubmitting. For code-level details see [the client contract](https://github.com/cogniloom/dayguild/blob/ba3ab92/web/src/api.ts).

## Model Context Protocol

The hosted endpoint is `https://app.dayguild.com/mcp`. Configure an authorized client with a scoped Dayguild bearer credential for the intended Guild. Never use a runner token or a browser cookie. The following describes the implementation in this edition.

### HTTP requirements

```http
POST /mcp HTTP/1.1
Host: app.dayguild.com
Content-Type: application/json
Accept: application/json, text/event-stream
MCP-Protocol-Version: 2026-07-28
Mcp-Method: server/discover
Authorization: Bearer <managed-by-client>
```

### Discovery request

```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "method": "server/discover",
  "params": {
    "_meta": {
      "io.modelcontextprotocol/protocolVersion": "2026-07-28",
      "io.modelcontextprotocol/clientCapabilities": {}
    }
  }
}
```

The method header and version must match the JSON body. For `tools/call` and `prompts/get` supply `Mcp-Name` matching the name. For `resources/read` it matches the URI. The server also recognizes the older 2025-11-25, 2025-06-18 and 2025-03-26 protocol versions with the initialization flow.

Start with `tools/list` and read `workspace_get` before any mutation. Use current entity versions. Inspect both JSON-RPC errors and the tool result’s `isError` flag. HTTP 200 alone does not confirm a write.

A missing accepted media type can cause 406. Non-JSON content can cause 415. The handler limits each request to 2 MiB. On 429 pause and reduce concurrency.

## Resource limits and health checks

The following are application limits in the Guild gateway of the reference build. Reverse proxies, external providers and the underlying board can impose additional limits. Multiple counters can apply to one request.

| Counter | Requests per minute |
| --- | --- |
| Address, regular paths | 300 |
| Address, MCP | 100 |
| Authenticated bearer, Guild and member | 90 |
| Browser account | 180 |
| Worker, Guild and member, excluding events and live polling | 160 |
| Worker events and live polling, by address and by Guild and member | 640 |
| Manual pairing, control and chat combined per member | 18 |
| Login, join and callback by address | 30 |
| Start pairing by address | 6 |
| Approve pairing by member | 6 |

### Concurrency and timeouts

- The gateway separates 64 ordinary request slots, 64 event stream slots and 256 long-poll claim slots. A second simultaneous waiting claim for the same Guild and member can return 429.
- The interactive enqueue path rejects a busy personal queue at 32 live, non-review jobs. The default Guild store cache holds up to 24 open stores.
- The worker’s HTTP timeout is 40 seconds. An idle wait can take 25 seconds. Configure the proxy to allow this. Transient claim failures back off to a maximum delay of 30 seconds.
- Pairing requests expire after 600 seconds. After approval, the worker has 60 seconds to collect the token. Pending records are held in memory. An expired or already used request returns 410.

### Health verification

```sh
curl -fsS https://app.dayguild.com/healthz
```

Expect a JSON body containing `"status":"ok"`. This endpoint checks service responsiveness. Independently verify sign-in, a worker claim, an interactive reply, a synthetic task and its review. Avoid repeated synthetic traffic against a production tenant.
