# Invite one project reviewer and publish results

A reviewer can use Dayguild from a phone or another computer. Only the publisher needs access to the project checkout and build tools. Invitations and issues work even when storage is disconnected.

## What to do in the project

1. Open a project as the Guild owner and choose **Invite reviewer**. Check **Project reviewer · [project name]** in the access selector. A **Guild editor** invitation is broader. Leave source access unchecked for ordinary testers. Existing invitations and editor memberships keep their old privileges. To replace one, remove the existing member before sending a fresh invitation.
2. The recipient signs in with the invited address within 48 hours. They land in **Issues**, **Ready for review** and **Builds**. If they own a different Guild, a later login can open that Guild first. Switch back through the Guild selector. The new role covers one project, without its children, other projects, the member directory or private runs.
3. Reviewers create unassigned issues and comment on existing ones. A maintainer checks the report and assigns work through the owner account connected to the build computer. A reviewer cannot edit, close or archive issues, assign agents, run tools, or change storage.
4. Open **Results** in the project or **View media and builds** on an issue. Compare images, switch between audio samples at the same time, watch clips, and check the file list. To flag a detail, open the file, pause playback and use **Comment here**. A time on a comment returns to that point. A file's checksum can be compared with the downloaded file.
5. **Request changes** or **Approve revision** records a human decision on that revision. The owner can **Accept build** only for an approved, launch-checked build. Previous accepted builds stay in the history. Issue closure, agent follow-up and release remain separate actions.

The role exposes shared issue text and comments, including old ones. Inspect these before inviting anyone. Titles, summaries, test notes, relative change paths and media can disclose project details. Only owners and reviewers with source access see published archives of editable files, text patches and comments pinned to those files. Ordinary members with project, record and comment access can see the corresponding media and builds. Source access never grants repository or machine access.

Review alerts are in-app. Mention `@reviewers` or `@Full Name` in an issue comment. **Daily summary** shows one summary per browser day when the project is open. **Muted** leaves the review queue available without alerts. The page checks for updates while visible. Use **Refresh** to check immediately.

## Connect private storage once per project

The project owner supplies the storage account and pays its provider directly. Dayguild has no shared upload bucket. The owner can choose to leave results disabled.

1. Enable Cloudflare R2 in the owner's account, check the account's billing terms and create a dedicated **private** bucket. Leave public bucket access and public domains off. Use one bucket, Worker and signing secret per project. Set usage alerts. Do not apply a blanket object expiration rule to published files.
2. Create a dedicated module Worker using [gateway.mjs](../storage/gateway.mjs) as the complete entrypoint. In the dashboard bind the bucket under **RESULTS**. Use a standard HTTPS address such as `https://project-review.example.workers.dev`. Give the Worker no other storage bindings. The included [configuration](../storage/cloudflare.config.ts) is an alternative starting point for the Cloudflare CLI. Give each deployment a unique name and confirm which bucket it binds before using it.
3. Generate a fresh key locally with `openssl rand -hex 32`. Put those 64 lowercase hex characters in the encrypted Worker secret **RESULTS_SIGNING_KEY**. If the Guild origin differs from `https://app.dayguild.com`, set **DAYGUILD_ORIGIN** to the exact public HTTPS origin with no trailing slash. Disable request URL logging and caches for this Worker. Publish the Worker. Keep the key out of chat, URLs, source and logs.
4. In Dayguild choose **Results → Connect storage**, paste the Worker origin and the same project secret, then save. Dayguild encrypts the secret. Never give it Cloudflare API credentials. Saving validates the format. Prove the connection by publishing a small test file before starting a large job.
5. On the owner's computer install a compatible Connect 2.3 build, pair it, approve local execution and link a trusted managed source through **Project workspaces**. Check the source shows **Ready**. Open **Results → Set up publishing on the connected computer**. Run the supplied command while the worker is idle.

```sh
dayguild execution publish PROJECT_ID https://project-review.example.workers.dev
dayguild execution status
```

For a playable Linux game, append the absolute path of a locally trusted packager to the publish command. Append `--source` last only when editable source exports are intended. See [Connect publication and Unreal packaging](publisher.md) for the manifest, file limits, approved Git checkout, launch check and queue recovery. Re-enrolling changes the local grant. Let pending transfers finish before doing so.

## Where the files travel

| From | To | Contents |
| --- | --- | --- |
| Connect | Dayguild | Assignment reservation, bounded manifest, hashes and signed receipts |
| Connect | Owner's Worker and bucket | Selected bytes, sent directly in up to 16 MiB parts |
| Reviewer's browser | Dayguild | Review history, decisions, requests for a temporary URL |
| Reviewer's browser | Owner's Worker | Media, range requests, source or game downloads |
| Owner's Worker | Dayguild | Signed authorization checks, with no file body |

Each publication is tied to a specific assignment and installation. Every file requires a matching size, SHA-256 and object version before the revision appears. After publication the build computer can go offline. Dayguild and the owner's Worker must remain reachable. Hosted **Assets** accepts text up to 100,000 bytes per write. Existing files are still readable with their existing permissions. Standalone installations retain the original asset workflow.

Read URLs are bearer links that expire in five minutes. Anyone holding one could use it during that period, so share the issue link instead. Each new GET, HEAD and range also requires a live issuing session, current project and file access, and an active revision. **Revoke access**, session termination, project pause or membership removal blocks new requests. A transfer already underway or a saved copy cannot be recalled. Use **Refresh link** to resume a preview after expiry. Large downloads may require a new link if interrupted.

## Retention and recovery

- Cleanup is off by default. To enable it, set **RESULTS_ORIGIN** to the Worker's exact public origin, **RESULTS_RETENTION_DAYS** to an integer from 7 to 3650, and add a scheduled trigger such as `*/15 * * * *`. Test with a disposable bucket first. The trigger checks up to 12 objects per run and advances a cursor. It can permanently delete files.
- Once the age threshold passes, the Worker requests permission for each object. Dayguild atomically withdraws the revision before authorizing removal. Ready, changes-requested and revoked revisions can expire. An approved revision is retained while approved. An accepted build's revision remains pinned even after access is revoked. Clean up expired incomplete reservations separately from incomplete multipart parts, which the bucket lifecycle should abort after the seven-day retry window. Unknown objects and unconfirmed withdrawals are skipped.
- Keep an independent backup of accepted builds and source. Revoking access affects viewing only. Disconnecting a store hides its history until the same endpoint is reconnected. To rotate a key, update the Worker and Dayguild together and recheck a file. Pending transfers use the original configuration version and can require a new publication. Stop future local publication with `dayguild execution unpublish PROJECT_ID`. Existing upload grants can last two hours. Rotate the Worker secret for an immediate stop.
- The example verifies packaging, file types and hashes. Use a trusted build machine, inspect the approved source and scan downloads in your release process. A successful launch does not prove a game is safe or playable on a second machine.

## Upgrade and pilot

Build the web client and Guild service together using Go 1.24 or newer. Back up the registry and all Guild databases together before starting the upgraded service. The registry migration adds reviewer scope and source permissions to both invitations and memberships. Drain older instances before starting the new version. Older positional inserts and authorization behavior are incompatible. For rollback, stop new traffic and restore a matching service and database backup together.

First test with an owner, a new reviewer and two projects in a disposable Guild. Confirm direct links to the sibling fail, create an unassigned issue, publish a small comparison, test seeking and compare a downloaded hash. Stop the publisher and repeat the read. Remove the reviewer and retry a previously copied URL. Test a real packaged game on a second, clean machine before promoting it.

Run the storage checks from the repository root with Node 22.19 or newer and the repository's Go test prerequisites installed.

```sh
npm ci --prefix storage --ignore-scripts --no-audit
npm --prefix storage test
NODE_PATH="$PWD/storage/node_modules" DAYGUILD_TEST_MINIFLARE=1 go test -race -count=1 -run '^TestResultMiniflare$' ./internal/codex
```

For more on the independent storage service, see [R2 bucket bindings](https://developers.cloudflare.com/r2/api/workers/workers-api-reference/) and [multipart uploads](https://developers.cloudflare.com/r2/api/workers/workers-multipart-usage/).
