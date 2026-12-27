# Building a release

Pull requests and pushes to main run the [CI workflow](../.github/workflows/ci.yml). It checks formatting, the web app, SQLCipher-backed Go tests, the push relay, account protocol, mobile configuration, generated website and Docker quickstart. Connect tests run on Linux, macOS and Windows.

CI also runs on merge queues and weekly. It checks Actions syntax, runs Go vet and race tests, and audits Go, accounts, push and screenshot dependencies. Pull requests fail dependency review for new high or critical findings. The full docs/site npm audit runs weekly in a separate job while existing build-tool findings are resolved. It does not gate releases.

## Choose a version

Dayguild uses the numeric part of `internal/core/version.go`. Run `python3 scripts/version.py` to print it. Untagged builds retain `-dev`. Tagged builds embed the exact version without the leading `v` in the server and image. Connect has its own independent updater version in `internal/codex/connect.version`. Before the next release, run one of these commands and commit the changed version file for review.

- `python3 scripts/version.py --bump patch` for compatible fixes
- `python3 scripts/version.py --bump minor` for compatible features
- `python3 scripts/version.py --bump major` for breaking changes

Run the [Release workflow](../.github/workflows/release.yml) manually for a dry run. It reruns CI and uploads the files as a temporary Actions artifact. To publish from a clean checkout of the reviewed main commit after CI passes, use the following commands.

```sh
tag="v$(python3 scripts/version.py)"
python3 scripts/version.py --tag "$tag"
git tag -a "$tag" -m "Dayguild $tag"
git push origin "refs/tags/$tag"
```

For a prerelease, append a suffix such as `-rc.1` to the tag before validation. Keep preview packages off the stable Connect update channel. Build metadata with `+` is excluded for Docker compatibility. Never reuse a published tag.

The workflow checks main ancestry and tag consistency before running CI. Only the publisher can write a GitHub Release. It verifies checksums, version, revision and the current tag target without executing repository code. The workflow has no production host credentials.

To build locally on Linux x86-64, install the tools from [the local guide](local.md) and run

```sh
bash scripts/release.sh
(cd dist && sha256sum --strict -c SHA256SUMS)
docker load -i dist/dayguild-server.tar.gz
docker image inspect "dayguild:$(cat dist/VERSION)"
```

The checksummed `VERSION` and `REVISION` files identify the release and Git commit. The Docker image carries matching OCI labels. The output includes the server image, the static site, four Connect archives, PowerShell and Bash installers, and checksums. Site deployment serves the archives and their adjacent checksum files at `/downloads/files/`. The Connect packaging script checks the pinned upstream Codex archives before extracting executables. Set `CODEX_CACHE` to an existing archive cache to reuse downloads.

Put each archive and its adjacent `.sha256` and `.version` files in the gateway downloads directory. The version file binds the release to the archive digest. Replace files atomically, publishing the version file last. **Connected hosts** only offers an update when the metadata matches the actual package. Check one installation after resuming its service before rolling out the other hosts.

The Windows and macOS packages are unsigned previews. Keep platform protections enabled. [Native mobile builds](../mobile/README.md) require separate signing, association and notification configuration. Production rollout is a separate operation with staging checks.
