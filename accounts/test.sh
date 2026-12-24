#!/bin/sh
set -eu
cd "$(dirname "$0")"
base=$(mktemp -d)
trap 'rm -rf "$base"' EXIT
UV_PROJECT_ENVIRONMENT="$base/venv" uv sync --locked --no-install-project --python 3.12
PYTEST_DISABLE_PLUGIN_AUTOLOAD=1 "$base/venv/bin/python" -B -m pytest -p anyio.pytest_plugin -p no:cacheprovider -q test_accounts.py
