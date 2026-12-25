# Dayguild technical documentation

**Edition 2026.12** · Connect 2 · Bundled Codex 0.179.0 · [Application baseline ba3ab92](https://github.com/cogniloom/dayguild/tree/ba3ab9233d8cd16a4764d9943c0d72adcbecfd2a)

[Technical manual · PDF](https://github.com/cogniloom/dayguild/releases/download/manual-2026.12/Dayguild-Technical-Manual-2026.12.pdf) · [Data transfer reference · PDF](https://github.com/cogniloom/dayguild/releases/download/manual-2026.12/Dayguild-Data-Transfer-Reference-2026.12.pdf) · [Offline kit · ZIP](https://github.com/cogniloom/dayguild/releases/download/manual-2026.12/Dayguild-Documentation-2026.12.zip) · [Checksums](https://github.com/cogniloom/dayguild/releases/download/manual-2026.12/SHA256SUMS)

## Start with the procedure

| Objective | Read |
| --- | --- |
| Install the Connect client | [Windows](manual/01-installation.md#install-on-windows) · [macOS](manual/01-installation.md#install-on-macos) · [Linux](manual/01-installation.md#install-on-linux) |
| Sign in from a personal computer | [Pair the machine](manual/01-installation.md#pair-a-computer) · [Authorize and verify](manual/01-installation.md#authorize-openai-and-verify) |
| Run a private worker | [Command reference](manual/02-connect.md#command-reference) · [Service environment](manual/02-connect.md#runner-environment-reference) · [Docker](manual/02-connect.md#headless-and-container-operation) |
| Manage the installation | [Paths](manual/02-connect.md#file-locations-and-ownership) · [Login supervision](manual/02-connect.md#start-and-stop-at-login) · [Updates](manual/02-connect.md#upgrade-move-or-roll-back) |
| Remove Connect | [Windows](manual/02-connect.md#uninstall-on-windows) · [macOS and Linux](manual/02-connect.md#uninstall-on-macos-and-linux) |
| Configure the team | [Workspace](manual/03-workflows.md) · [Models](manual/03-workflows.md#configure-model-defaults) · [Role and handoff](manual/03-workflows.md#configure-a-role-and-test-handoff) · [Rembero](manual/03-workflows.md#share-a-rembero-decision) |
| Exchange project data | [Import and export](manual/04-data.md) · [Duplicate test file](manual/examples/jira.csv) |
| Operate a local board | [Start](manual/05-server.md) · [Backup](manual/05-server.md#back-up-the-local-volume) · [Restore](manual/05-server.md#restore-onto-an-empty-volume) |
| Operate a hosted service | [Gateway configuration](manual/05-server.md#configure-the-guild-gateway) · [Identity and optional services](manual/05-server.md#identity-and-optional-services) |
| Integrate clients | [Architecture and job states](manual/06-interfaces.md) · [HTTP](manual/06-interfaces.md#browser-and-worker-http-contracts) · [MCP](manual/06-interfaces.md#model-context-protocol) |
| Diagnose an incident | [Installation](manual/07-recovery.md) · [Job failures](manual/07-recovery.md#connection-and-job-failures) · [Local service recovery](manual/07-recovery.md#local-service-recovery) |

## Use offline

Extract the entire ZIP. Open the two PDFs for a printable, linked edition or read the Markdown under `source/manual/`. Figures use relative paths. Product mappings are in `source/transfers.md` with 23 input examples in `source/samples/`. The terminal reference is available on systems with man installed.

```sh
man -l source/manual/dayguild.1
```

The Markdown walkthrough uses an isolated Guild, simulated provider events and a disposable local board. The displayed pairing digits have expired. Model availability and delivery options depend on the account and deployment.

## Maintain this edition

The [publishing instructions](https://github.com/cogniloom/dayguild/tree/main/docs/tools) describe the source files, screenshots, print layout, checks and packaging. Additional implementation notes cover [local storage](local.md), [hosted deployment](hosting.md) and [software releases](releases.md).
