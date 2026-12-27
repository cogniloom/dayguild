# Dayguild technical documentation

[Read the online documentation](https://dayguild.com/docs/) · [Connect](https://dayguild.com/docs/configure/) · [Troubleshooting](https://dayguild.com/docs/troubleshooting/) · [Migration guides](https://dayguild.com/docs/migrate/)

The [Docusaurus project](site/README.md) is the published reference. The following source chapters provide the shared procedures, examples and figures.

## Start with the procedure

| Objective | Read |
| --- | --- |
| Install the Connect client | [Windows](manual/01-installation.md#install-on-windows) · [macOS](manual/01-installation.md#install-on-macos) · [Linux](manual/01-installation.md#install-on-linux) |
| Sign in from a personal computer | [Pair the machine](manual/01-installation.md#pair-a-computer) · [Authorize and verify](manual/01-installation.md#authorize-openai-and-verify) |
| Run a private worker | [Command reference](manual/02-connect.md#command-reference) · [Service environment](manual/02-connect.md#runner-environment-reference) · [Docker](manual/02-connect.md#headless-and-container-operation) |
| Manage the installation | [Paths](manual/02-connect.md#file-locations-and-ownership) · [Background service](manual/02-connect.md#manage-the-connect-background-service) · [Updates](manual/02-connect.md#upgrade-move-or-roll-back) |
| Remove Connect | [Windows](manual/02-connect.md#uninstall-on-windows) · [macOS and Linux](manual/02-connect.md#uninstall-on-macos-and-linux) |
| Configure the team | [Workspace](manual/03-workflows.md) · [Models](manual/03-workflows.md#configure-model-defaults) · [Role and handoff](manual/03-workflows.md#configure-a-role-and-test-handoff) · [Rembero](manual/03-workflows.md#share-a-rembero-decision) |
| Exchange project data | [Import and export](manual/04-data.md) · [Duplicate test file](manual/examples/jira.csv) |
| Operate a local board | [Start](manual/05-server.md) · [Backup](manual/05-server.md#back-up-the-local-volume) · [Restore](manual/05-server.md#restore-onto-an-empty-volume) |
| Operate a hosted service | [Gateway configuration](manual/05-server.md#configure-the-guild-gateway) · [Identity and optional services](manual/05-server.md#identity-and-optional-services) |
| Integrate clients | [Architecture and job states](manual/06-interfaces.md) · [HTTP](manual/06-interfaces.md#browser-and-worker-http-contracts) · [MCP](manual/06-interfaces.md#model-context-protocol) |
| Diagnose an incident | [Installation](manual/07-recovery.md) · [Job failures](manual/07-recovery.md#connection-and-job-failures) · [Local service recovery](manual/07-recovery.md#local-service-recovery) |

## Terminal reference

From the repository root, open the Connect command reference with `man -l docs/manual/dayguild.1`.

## Maintain the documentation

Follow the [website build instructions](site/README.md) to preview and check the documentation. The [screenshot guide](tools/README.md#updating-the-screenshots) uses a disposable workspace and simulated provider events. Additional notes cover [local storage](local.md), [hosted deployment](hosting.md) and [software releases](releases.md).
