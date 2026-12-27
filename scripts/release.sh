#!/usr/bin/env bash
# Build locally or in a read-only Actions job. Publishing is a separate step.
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ -e dist ]]; then
    echo 'Move the existing dist directory before building a new release.' >&2
    exit 1
fi
args=(--development)
if [[ -n ${RELEASE_TAG:-} ]]; then args=(--tag "$RELEASE_TAG"); fi
version=$(python3 scripts/version.py "${args[@]}")
revision=$(git rev-parse HEAD)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/dist"
python3 comparisons/build.py
npm ci --prefix docs/site --ignore-scripts --no-audit
npm --prefix docs/site run publish-docs
python3 scripts/sync-marketing.py
python3 tests/marketing.py
python3 cmd/dayguild-worker/package.py --fetch "${CODEX_CACHE:-$work/codex}" "$work/dist"
(cd "$work/dist" && sha256sum --strict -c ./*.sha256)
cp -R marketing "$work/site"
python3 distribution/publish.py --packages "$work/dist" --site "$work/site"
cp "$work/site"/install.{ps1,sh} "$work/dist/"
bash -n "$work/dist/install.sh"
tar -C "$work/site" -czf "$work/dist/dayguild-site.tar.gz" .
printf '%s\n' "$version" > "$work/dist/VERSION"
printf '%s\n' "$revision" > "$work/dist/REVISION"
docker build --target app --tag "dayguild:$version" \
    --build-arg "DAYGUILD_VERSION=$version" \
    --label "org.opencontainers.image.version=$version" \
    --label "org.opencontainers.image.revision=$revision" \
    --label "org.opencontainers.image.source=https://github.com/cogniloom/dayguild" .
docker save "dayguild:$version" | gzip -n > "$work/dist/dayguild-server.tar.gz"
(cd "$work/dist" && sha256sum ./* > SHA256SUMS)
mv "$work/dist" dist
