#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ ! -e .env ]]; then
    password=$(od -An -N24 -tx1 /dev/urandom | tr -d '[:space:]')
    [[ ${#password} == 48 ]]
    (
        umask 077
        set -C
        {
            printf 'STRATA_ADMIN_PASSWORD=%s\n' "$password"
            for name in STRATA_DB_KEY STRATA_GITHUB_DB_KEY STRATA_INTEGRATION_KEY; do
                key=$(od -An -N32 -tx1 /dev/urandom | tr -d '[:space:]')
                [[ ${#key} == 64 ]]
                printf '%s=%s\n' "$name" "$key"
            done
        } > .env
    )
fi
unset STRATA_ADMIN_PASSWORD STRATA_DB_KEY STRATA_GITHUB_DB_KEY STRATA_INTEGRATION_KEY
docker compose up --build --wait
echo 'Open http://localhost:7080 and sign in as admin@localhost.test with the initial password from .env.'
