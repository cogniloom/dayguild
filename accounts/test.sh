#!/bin/sh
set -eu
cd "$(dirname "$0")"
base=$(mktemp -d)
trap 'rm -rf "$base"' EXIT
revision=2f74bfa87adb64c349ca860ba2d9118928facda2
archive="$base/loomledger.tar.gz"
if [ -n "${LOOMLEDGER_ARCHIVE:-}" ]; then
    cp "$LOOMLEDGER_ARCHIVE" "$archive"
else
    curl -fsSL "https://codeload.github.com/cogniloom/loomledger/tar.gz/$revision" -o "$archive"
fi
echo "a1712b998d437830f5bdacdf9a97ac62c6fd66e672d353c3e685593bf014e723  $archive" | sha256sum -c -
tar -xzf "$archive" -C "$base" --strip-components=1
uv sync --project "$base" --locked --no-install-project --python 3.12
PYTHONPATH="$base/src" PYTEST_DISABLE_PLUGIN_AUTOLOAD=1 "$base/.venv/bin/python" -B -m pytest -p no:cacheprovider -q test_accounts.py
