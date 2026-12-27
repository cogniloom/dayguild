# Building a release

Pull requests and pushes to main run the [CI workflow](../.github/workflows/ci.yml). It checks formatting, the web app, SQLCipher-backed Go tests, the push relay, account protocol, mobile configuration, generated website and Docker quickstart. Connect tests run on Linux, macOS and Windows.

Run the [Release workflow](../.github/workflows/release.yml) manually for a dry run. It reruns CI and uploads the files as a temporary Actions artifact. An authorized maintainer can push a version tag such as `v0.1.0-beta.1` on a reviewed commit to publish a GitHub Release after all jobs pass. Tags with a suffix become prereleases. Only the publishing job has write access. It downloads the build artifact and verifies the hashes without running repository code. The workflow has no production host credentials.

To build locally on Linux x86-64, install the tools from [the local guide](local.md) and run

```sh
bash scripts/release.sh
(cd dist && sha256sum --strict -c SHA256SUMS)
docker load -i dist/dayguild-server.tar.gz
```

The output includes the server image, the static site, four Connect archives, PowerShell and Bash installers, and checksums. Site deployment serves the archives and their adjacent checksum files at `/downloads/files/`. The Connect packaging script checks the pinned upstream Codex archives before extracting executables. Set `CODEX_CACHE` to an existing archive cache to reuse downloads.

Set the Connect version in `internal/codex/connect.version` for each release. Put each archive and its adjacent `.sha256` and `.version` files in the gateway downloads directory. The version file binds the release to the archive digest. Replace files atomically, publishing the version file last. **Connected hosts** only offers an update when the metadata matches the actual package. Check one installation after resuming its service before rolling out the other hosts.

The Windows and macOS packages are unsigned previews. Keep platform protections enabled. [Native mobile builds](../mobile/README.md) require separate signing, association and notification configuration. Production rollout is a separate operation with staging checks.
