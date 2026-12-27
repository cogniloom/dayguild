#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

case ${1:-all} in
  web) exec sh scripts/test-frontend.sh ;;
  all) sh scripts/test-frontend.sh ;;
  go) ;;
  *) echo 'Usage: bash scripts/test.sh [all|web|go]' >&2; exit 2 ;;
esac

cipher=$(mktemp -d)
trap 'rm -rf "$cipher"' EXIT
sh scripts/build-sqlcipher.sh "$cipher"
export CGO_ENABLED=1 DAYGUILD_TEST_CIPHER=1
export CGO_CFLAGS="-I$cipher" CGO_LDFLAGS="-L$cipher -lsqlite3 -lcrypto -lm -ldl -lpthread"
if [[ ${DAYGUILD_CI:-} == 1 ]]; then
    go vet -mod=vendor ./...
    govulncheck ./...
    export GOFLAGS=-race
fi
go test -mod=vendor -count=1 ./...
