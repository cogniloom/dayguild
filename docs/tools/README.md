# Publishing the technical manuals

Use Node 22 or 24, Python 3.11 or newer, npm and a Linux environment supported by Playwright Chromium. From the repository root run

```sh
npm ci --prefix docs/tools --ignore-scripts
docs/tools/node_modules/.bin/playwright install chromium
npm --prefix docs/tools test
npm --prefix docs/tools run build
(cd build/manual && sha256sum --strict -c SHA256SUMS)
```

The build produces two searchable, bookmarked A4 PDFs, one ZIP with both PDFs and offline sources, and the digest list under `build/manual/`. Source chapters are tracked in `docs/manual/`. Each second-level heading starts a new printed sheet. Keep examples executable and verify command output in disposable profiles. Do not edit the PDFs. The renderer fails on duplicate headings, unreferenced images, missing links inside the PDFs and text overflow.

The transfer reference and 23 starter files use `comparisons/transfers.json` and `comparisons/manuals.py`. Check the user interface presets and transfer tests when changing column names. A product preset describes a file format. It cannot certify import behavior on a third-party account.

## Updating the screenshots

The Guild figures come from `TestBrowserConnect` in `internal/guild/browser_test.go`. It starts an isolated app, creates a disposable identity and simulates worker and provider responses. It blocks other origins. After following the native test setup, enable the optional capture path.

```sh
export DAYGUILD_PLAYWRIGHT="$PWD/docs/tools/node_modules/playwright"
export DAYGUILD_SCREENSHOTS="$(mktemp -d)"
export DAYGUILD_MANUAL_CAPTURE=1
bash scripts/test.sh web
bash scripts/test.sh go
```

Review only `figure-*.png` from that temporary directory. Replace the matching documentation assets after checking text, account labels, visibility and captions. Do not publish full test output, live credentials, profile directories, verification links or customer data. A local fixture’s one-time comparison number expires with the disposable server.

For the other two screenshots use the standalone board from chapter 5. Capture the login form with an empty password, then restore a sample Launch pilot project with the three task titles from the validation table. Check the overview at 1250 by 820. Capture only the test workspace. The two diagrams are editable SVGs.

## Release procedure

1. Set the edition and application baseline in `build.mjs`, then update the cover date, repository links and terminal reference. Review source drift in installer roots, worker settings, protocol versions and job deadlines.
2. Run the commands above. Check both rendered contents pages, linked destinations and figures. Verify the archive offline. Confirm that package examples are synthetic.
3. Publish the exact reviewed commit with a dedicated `manual-YYYY.MM` tag. Attach the two PDF files, ZIP and SHA256SUMS to a separate GitHub release. Leave the software release pointer unchanged. A `v*` tag triggers the software delivery pipeline.
4. Redownload the release assets, verify the digests and confirm links from the repository’s documentation index.
