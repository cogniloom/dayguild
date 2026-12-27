# Dayguild documentation screenshots

Install the browser tools from the repository root.

```sh
npm ci --prefix docs/tools --ignore-scripts
docs/tools/node_modules/.bin/playwright install chromium
```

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

For the other two screenshots use the [standalone board](../manual/05-server.md). Capture the login form with an empty password, then restore a sample Launch pilot project with the three task titles from the validation table. Check the overview at 1250 by 820. Capture only the test workspace. The two diagrams are editable SVGs.
