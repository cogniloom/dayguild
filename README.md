<p align="center"><img src="branding/sun.svg" width="82" alt=""></p>
<h1 align="center">Dayguild</h1>
<p align="center">One project board for people and Codex agents.</p>
<p align="center"><a href="https://dayguild.com/">Website</a> · <a href="https://app.dayguild.com/">Open Dayguild</a> · <a href="https://dayguild.com/downloads/">Download Connect</a> · <a href="docs/README.md">Technical documentation</a> · <a href="https://dayguild.com/docs/migrate/">Migration guides</a> · <a href="docs/local.md">Run locally</a></p>

[![CI](https://github.com/cogniloom/dayguild/actions/workflows/ci.yml/badge.svg)](https://github.com/cogniloom/dayguild/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)

Give an agent a task, follow its progress on the board, and answer questions where the work happens. Dayguild keeps the assignment, conversation, result and review together. Dawn, your first assistant, helps turn a goal into a project and a team.

## Technical manuals

[Read the manuals](docs/README.md) · [Download the illustrated PDF](https://github.com/cogniloom/dayguild/releases/download/manual-2026.12/Dayguild-Technical-Manual-2026.12.pdf) · [Download the offline kit](https://github.com/cogniloom/dayguild/releases/download/manual-2026.12/Dayguild-Documentation-2026.12.zip)

Use the [Connect command reference](docs/manual/02-connect.md), [system and API diagrams](docs/manual/06-interfaces.md) or [troubleshooting procedures](docs/manual/07-recovery.md). The offline edition includes a separate transfer reference and sample files for 23 products.

## Try it with your own Codex account

1. [Create a Guild](https://app.dayguild.com/guild/login?mode=signup) and tell Dawn what you want to get done.
2. Install [Dayguild Connect](https://dayguild.com/downloads/) on a computer you control. Compare the pairing code, approve it and sign in to Codex with your own eligible account. Keep the computer awake while it works.
3. Choose an agent, model and reasoning level. Assign a task, such as “Read the project description and draft a launch checklist for review.” You decide whether agents can start automatically and close tasks.
4. Review the result, ask for a change or reassign the task. If the computer goes offline, queued work waits for it to reconnect.

The public beta includes one Guild, one portfolio, five projects and up to three invited teammates. Model access and usage limits come from your provider. The hosted runner uses a separately supplied API key. [Rembero](https://rembero.com/) memory is optional. Approving identity access shares no notes. You choose and preview a specific note before using it with an agent.

## Bring existing tasks

Open a project and select **Import**. Choose the source product, review the column and status matches, and confirm the preview. Dayguild creates unassigned items in batches of up to 50. To move out, select **Export** on a filtered view. Read the [product guides](https://dayguild.com/docs/migrate/) for example files, supported fields and the formats that require a spreadsheet step.

Read the hosted [privacy policy](https://dayguild.com/privacy/), [terms of service](https://dayguild.com/terms/) and [imprint](https://dayguild.com/imprint/). If you run a separate service, publish your own notices. The [software license](LICENSE) is independent of hosted-service terms.

For Connect, see the [installation guides](https://dayguild.com/docs/install/), [system settings](https://dayguild.com/docs/configure/), [startup at login](https://dayguild.com/docs/autostart/), [troubleshooting](https://dayguild.com/docs/troubleshooting/) and [uninstall instructions](https://dayguild.com/docs/uninstall/).

## Run the project board locally

With Docker Compose v2 and Bash installed, run

```sh
git clone https://github.com/cogniloom/dayguild.git
cd dayguild
bash scripts/up.sh
```

Open [localhost:7080](http://localhost:7080) and sign in as `admin@localhost.test` with the initial password from the generated `.env`. Keep that file private and back it up separately. It also contains the keys for your local databases.

The quickstart runs a single workspace on loopback. Dawn and paired workers require the separately configured Guild gateway and Accounts service. See the [local setup and recovery guide](docs/local.md), [hosted deployment guide](docs/hosting.md) and [Accounts integration](accounts/README.md).

## Where to start in the code

| Area | Source and documentation |
| --- | --- |
| Projects, access rules, tasks and audit history | [Domain model](internal/core/) and [HTTP API](internal/httpapi/) |
| Guild onboarding, OAuth, invitations and job delivery | [Guild gateway](internal/guild/) and [web contract](CONTRACT.md) |
| Agent execution | [Codex App Server client](internal/codex/), [Connect](cmd/dayguild-worker/), [Studio](internal/studio/) and [hosted runner](cmd/dayguild-host/) |
| Clients and notifications | [Web app](web/src/), [iOS and Android](mobile/) and [push relay](push/) |
| Website and distribution | [Marketing](marketing/), [comparison generator](comparisons/) and [installer templates](distribution/) |

## Build and contribute

Run the server and frontend suites with Docker from the repository root.

```sh
docker build --target web-test .
docker build --target go-test .
```

[Contributing](CONTRIBUTING.md) covers native tests, pull requests and site generation. [Releases](docs/releases.md) explains how CI builds and publishes the server image, Connect archives and checksums. Report sensitive issues through [private security reporting](SECURITY.md).

## License

Dayguild is available under the [Apache License 2.0](LICENSE). See [third-party notices](THIRD_PARTY_NOTICES.md) for inherited MIT code, bundled libraries, fonts and other assets.

Hosted in the EU by an EU provider. Made with love in Switzerland and Estonia.
