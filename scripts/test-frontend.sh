#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
tsc -p web/tsconfig.json
node --test tests/frontend/*.test.mjs web/tests/*.test.mjs
