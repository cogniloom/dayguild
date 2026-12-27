# Guild operations

## Create the initial workspace

A new owner signs up at [Dayguild](https://app.dayguild.com/guild/login?mode=signup) and completes email verification. Invited members should first follow the invitation for the intended address. Verify the active Guild before importing or sharing data.

![Dawn showing the six setup answers and Create workspace](figures/figure-workspace.png)

*Figure 3. Step 7 is the last opportunity to change the proposed project, team and acceptance criteria before creation.*

Enter a Guild name, goal, answer to the context question, first project name, roles and completion criteria. **Back** revises earlier answers. Choose **Create workspace** once. Verify the project appears under Workspace bases and the intended roles exist in Resources.

The hosted beta permits one owned Guild, one portfolio, five projects and three invited people. Use **Your guild → Members** to invite by email. Invitations expire after 48 hours. Use **Switch guilds** when working in someone else’s Guild.

## Check the runner before assigning

Open **Codex** in the Guild where the task lives. Choose **Check connection** and wait for the worker reply. A connected provider session can remain recorded while a device is offline.

![Connect Codex card with Online, Authorized and remaining usage](figures/figure-status.png)

*Figure 4. Online describes recent worker contact. Authorized describes the provider account. The usage window here is simulated.*

| Observation | Next action |
| --- | --- |
| Unpaired | Start the launcher and authorize the intended machine. |
| Offline | Wake the machine. Check the background service and run `dayguild resume` if needed. |
| Online, awaiting authorization | Complete provider sign-in. |
| Online, authorized, usage exhausted | Inspect the account window. Wait for reset before retrying. |
| Online, authorized, no work starts | Check the assigning member’s background setting and the job state. |

**Disconnect** ends provider access through this connection. **Unpair** revokes the worker pairing. Either can cancel live work. Use **Check connection** for a routine status refresh.

## Configure model defaults

Choose **Codex → My Codex defaults**. The account connection determines the available models and effort levels. A setting saved by another member does not configure your personal runner.

![Model and reasoning effort with both automation options off](figures/figure-defaults.png)

*Figure 5. Sample model and high effort are test values. The two checkboxes control independent permissions.*

1. Select the model. Select a reasoning effort supported by that model.
2. Keep both checkboxes clear for an interactive test. Choose **Save defaults**. Reload Codex and confirm the selections survived.
3. Select **Allow background work on assignments** only if you want automatic starts, then save. When enabled, Codex picks up new and existing open issues assigned to agents. Task details will go to the runner and consume account usage.
4. Keep **Allow eligible tasks to close without my review** clear when a person must accept the result. Enabling this setting cannot bypass a required workflow transition.

### Enable local execution

When the paired computer is idle, run `dayguild execution approve-for-me` and check `dayguild execution status`. This enables local commands, file edits and web search for eligible project assignments. The default allows four concurrent sessions across independent projects. Each project has a separate folder. Select a trusted checkout with `dayguild execution bind PROJECT_ID FOLDER` if needed.

Dawn can coordinate blocked assignments. An independent reviewer can inspect submitted work using read-only project access. Both use your Codex allowance. If Codex requires explicit human approval, check the command and working directory in **Decisions**. Choose **Approve once** or **Decline**. Each approval applies to a single live request.

### Validate the effective selection

For each field Dayguild considers a one-time choice, then the agent profile, then personal defaults. Inspect the resolved model and effort under the selectors. If a model disappears after an account change, clear incompatible overrides before selecting a replacement.

Open **Dawn** and ask a question. Press Enter to send, or Shift+Enter to add a line. Follow up in the same chat to keep the context. Choose **New chat** for a separate topic. Select an earlier chat in the sidebar to return to it. On a phone, open **Chats** first.

Try “What is blocking our sample release?” and then “Which checks are still missing?” Dawn can look up project status and other permitted Guild records on demand. A project does not have to appear in the conversation first. For sales or deployment questions, ask Dawn to identify the source and what it could verify. A completed task alone cannot confirm a sale or a live deployment.

## Configure a role and test handoff

Under **Resources**, create the specialist as an agent. Open **Agent profiles**, select its card and set its instructions. Dawn has a dedicated profile.

![Dawn profile with inherited model and effort and unsaved review instructions](figures/figure-profile.png)

*Figure 6. Inherit uses the saved defaults. The profile remains unchanged until Save profile succeeds.*

### Test one assignment

1. Save a narrow instruction such as “Check the rollout plan for an owner, a date and a stop condition. Record gaps and complete the rest of the review.”
2. In a test project create an open task. Include the plan and an expected output. Add the agent as a new assignee and save.
3. In **Dawn → Activity & assignments** find the task. Confirm that a run was created for the member who made the assignment. Saving the same assignee again does not create another assignment event.
4. For a handoff, specify the specialist and the decision they own. Verify the resulting assignee and task comment. A repeated target, an unauthorized resource or a cycle can block the handoff.

Agents can hand work to eligible agents without asking you to approve the transfer. Dawn is the preferred coordinator for cross-project work. The original member's permissions still apply. A handoff cannot grant access, authorize spending or approve a release.

**Acceptance** · Open the task and compare the result to the original criteria. Choose **Approve** only after review. If execution is enabled, inspect the changed files and test results. Confirm a release with deployment evidence.

### Review a proposed specialist

Virtual hiring is off by default for each owner in each Guild. Dawn can propose a missing role for your background assignments, including tasks handed to Dawn by another specialist.

1. As Guild owner, open **Agent profiles → Virtual hiring**. Select **Allow Dawn to propose virtual agents** and choose **Save hiring settings**.
2. In **Decisions**, check the proposed name, role, task and reason. Choose **Decline** to leave the task paused with Dawn, or **Approve & assign** to create one shared virtual agent and assign the task to it. Each hire requires your approval and grants no additional access.
3. After approval, verify the new agent in **Agent profiles** and the assignee on the task. Work can start when your runner is connected and background work is enabled.

To invalidate pending proposals, clear the checkbox and save the hiring settings.

## Answer a running request

For a connector prompt, review the tool and arguments or choose a listed answer. You can decline and continue the conversation. For a command requiring a human decision, inspect the working folder, command and reason before choosing **Approve once** or **Decline**. Keep passwords and login codes out of replies.

Background questions in **Decisions** explain what the agent tried and why it needs you. Agents may make one additional attempt to resolve a request internally within the existing turn limit. If that fails, the task history shows the blocker. Older handoff requests stay on the original task without an automatic answer or replay.

Open **Dawn**. A live question appears above the message box. Choose the button that says what you want to do. One click sends the answer to the waiting runner. If the question offers **Write a different answer**, enter your own wording and choose **Send answer**. For a form with several questions, complete the fields and choose **Send answers**.

Older decisions appear under **Questions for you** and above the project view. Choosing an option saves your answer and assigns the decision to Dawn. Background work follows your existing runner settings. You can reopen the decision to see the response or choose **View details** for its history.

![Desktop request showing the two launch week options](figures/figure-answer.png)

*Figure 7. Choose a date to send it immediately.*

![Phone layout with two date buttons](figures/figure-answer-mobile.png)

*Figure 8. The phone control sends the same structured answer.*

Wait for the run state to change. Answer any pending question before using **Guide this run** for further clarification. If another tab already answered, refresh and check the new prompt. Never supply a password, token or device code. **Interrupt run** stops an active turn. **Cancel** can also stop queued work. Review recorded activity before retrying.

## Manage a conversation

Open **Codex → Runner tools** and expand the named conversation. The current conversation determines which existing context a follow-up uses. Inspect the title before entering project information.

![Current thread with fork, compaction, archive, rename and goal controls](figures/figure-thread.png)

*Figure 9. The example conversation was renamed Launch planning. A saved goal is a separate operation.*

| Action | Use and verification |
| --- | --- |
| Rename | Enter a recognizable title, save and wait for the new label. |
| Fork | Branch from existing context. Check which thread is current before continuing. |
| Compact context | Request a shorter working context. This can consume provider usage. Review assumptions after compaction. |
| Archive | Move an unused conversation out of the active set. Restore it to resume later. |
| Save goal | Record a conversation objective. Check the returned goal before relying on it. It stays paused until the next message. |

These controls need a compatible personal runner. Dayguild sends an operation for the selected conversation and updates the thread after runner confirmation. If the operation is still pending, avoid sending another copy.

## Inspect capabilities and use Studio

Choose **Discover runner tools**. Wait for the response and expand a category. Each count is a report from this connection. A listed tool may still need setup or authorization.

![Connect 2 discovery response with Skills expanded](figures/figure-capabilities.png)

*Figure 10. The fixture reports one skill, one profile and one feature. Counts depend on the linked runner.*

### Check a separate local session

Open an interactive terminal and launch `dayguild studio`. At the Studio prompt enter `login` and confirm only the displayed request. Complete the separate OpenAI device authorization. Use `account` and `models` to inspect the result. Studio has its own profile. Signing in there does not pair a board worker.

## Studio command reference

Use an interactive terminal. Input redirection and background services are unsuitable for Studio. Studio connects to a local Codex App Server over pipes. It does not expose a Dayguild network endpoint or accept board assignments.

### Read-only inspection session

Enter these commands individually at the Studio prompt. Replace the sample path with a trusted local directory. Review each confirmation request before proceeding.

```text
account
models
project /absolute/path/to/repo
new
send List the top-level directories and their purpose
status
history
quit
```

| Command | Effect |
| --- | --- |
| `model <id>`, `effort <level>` | Override settings for subsequent turns. Changing model clears the effort override. |
| `project-write <path>` | Request workspace edits explicitly. Use `project` for read-only access. |
| `threads`, `resume <id>` | Find and resume a thread after selecting its project. |
| `steer <message>`, `interrupt` | Clarify or interrupt the active turn. |
| `palette`, `find goal` | Browse available methods and filter by name. |
| `help thread/read`, `template turn/start` | Inspect a method or obtain an input template. |
| `mcp`, `skills`, `plugins`, `limits` | Inspect integrations and available account capacity. |
| `pending`, `cancel` | List outstanding requests or discard a staged action. |
| `logout`, `quit` | End the private sign-in after confirmation, then exit. |

A local confirmation code authorizes one staged action. The provider device code belongs only on the provider sign-in page. Never paste either into chat. Local extensions run with your OS identity. Inspect project instructions before granting writes.

## Share a Rembero decision

Dayguild is the OAuth authority. Rembero is an optional client. Connecting identity and sharing a specific note are separate permissions.

![Dawn offering Connect Rembero or Not now](figures/figure-memory.png)

*Figure 11. Not now leaves the integration disabled. Accepting the identity link alone supplies no project note.*

1. Under **Your guild** choose **Connect Rembero** and inspect the identity grant. If using a separate existing Rembero account, sign in there first and choose **Settings → Link Dayguild**. Use the same verified email address.
2. Choose **Choose a note for Dawn**. Select a project and note. Review the Guild, revision and complete text before allowing the model to receive it.
3. Verify with a question whose answer depends on the selected decision. Each member can share one snapshot per Guild.
4. Use **Replace snapshot** to pick up later edits or **Stop sharing** for subsequent work. Previous outputs may retain the supplied content.

The standalone Codex plugin has separate authorization. Installing it does not select a snapshot for a Guild.

## Check notification delivery

Open **Notifications** in the relevant Guild. Check the inbox before investigating a missing email or push alert. Use a single test assignment, note the time and confirm the recipient.

![Delivery settings with email disabled and push unavailable](figures/figure-delivery.png)

*Figure 12. This browser fixture has no push configuration. The inbox and email setting remain available.*

| Channel | Configuration and test |
| --- | --- |
| Inbox | Verify the active account and Guild. Open the update, check the linked task and choose **Mark as read**. |
| Email | Enable **Email updates**, choose **Save preferences** and generate a new event. Check filtering and quarantine for the signed-in address. |
| Installed web app | Launch the app from the home screen. Choose **Enable on this device** if offered and allow OS notifications. Repeat for each device. |
| Mobile | Check browser or application permission, Focus settings and battery policy. A generic lock screen alert protects task content. Open Dayguild for details. |

If the inbox receives the event but the push control is unavailable, check browser support, installation mode and the deployment’s public push key. Operators should also check the relay configuration and provider credentials. Never include a subscription endpoint or token in a support report.
