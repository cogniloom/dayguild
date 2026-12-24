# Contributing to Dayguild

Start with a small change that you can explain and test. For a change to the Guild gateway or runner, include a test that covers cancellation, authorization or retry behavior where relevant. Use fixtures with invented data and keep real accounts, local paths and deployment files out of patches.

## Check a change

[Local setup](docs/local.md) describes the prerequisites and encrypted quickstart. Node 24, TypeScript 5.9.3, Python 3.12 with uv, and Go 1.26 are used for development. The native Go tests require a C compiler, binutils, gzip and the OpenSSL headers.

```sh
bash scripts/test.sh
./accounts/test.sh
(cd push && npm ci --ignore-scripts && npm test)
python3 mobile/check.py
```

Use `gofmt` on changed Go files. Edit TypeScript in `web/src`. A web build generates the JavaScript embedded in the Go binary. Preserve SQLCipher under `vendor/sqlcipher` when refreshing vendored Go dependencies.

For site changes, edit the homepage under `marketing` and the data or generator in `comparisons`. Run

```sh
python3 comparisons/build.py
python3 scripts/sync-marketing.py
python3 tests/marketing.py
```

Commit the synchronized app mirror. The generated comparison pages, sitemaps and download templates are build outputs. The [release script](scripts/release.sh) fills download placeholders with the actual archive sizes and hashes.

## Submit a pull request

Describe the user impact, your testing and any remaining limitations. Include screenshots for visual changes and a migration or rollback plan for changes to stored data. Contributions are licensed under Apache 2.0. Preserve upstream license notices. For private reports follow [the security policy](SECURITY.md).
