#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Builds the release archives for one version tag into dist/.
# Needs the web UI built first (cd web && npm ci && npm run build).
# Archives are reproducible: fixed file times (the commit time, in UTC),
# fixed permissions, sorted entries, no owner information, -trimpath and no
# cgo.
set -euo pipefail
umask 022
export TZ=UTC LC_ALL=C

tag="${1:?usage: scripts/release.sh vX.Y.Z}"
version="${tag#v}"
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

if [ ! -f internal/webui/dist/index.html ]; then
  echo "internal/webui/dist is empty: build the web UI first" >&2
  exit 1
fi
if [ ! -f "docs/release-notes/${tag}.md" ]; then
  echo "missing docs/release-notes/${tag}.md" >&2
  exit 1
fi

export SOURCE_DATE_EPOCH="$(git log -1 --format=%ct)"
export CGO_ENABLED=0
rm -rf dist
mkdir -p dist

targets="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64"
for target in $targets; do
  goos="${target%/*}"
  goarch="${target#*/}"
  name="displaylab_${version}_${goos}_${goarch}"
  stage="dist/stage/${name}"
  mkdir -p "$stage"
  exe="displaylab"
  [ "$goos" = windows ] && exe="displaylab.exe"
  GOOS="$goos" GOARCH="$goarch" go build -trimpath -buildvcs=true \
    -ldflags "-s -w -buildid= -X main.version=${version}" \
    -o "${stage}/${exe}" ./cmd/displaylab
  cp LICENSE THIRD_PARTY_NOTICES.md README.md "$stage/"
  chmod 0755 "$stage" "${stage}/${exe}"
  chmod 0644 "$stage/LICENSE" "$stage/THIRD_PARTY_NOTICES.md" "$stage/README.md"
  find "$stage" -exec touch -h -d "@${SOURCE_DATE_EPOCH}" {} +
  if [ "$goos" = windows ]; then
    (cd dist/stage && find "$name" -type f | sort | zip -X -q "../${name}.zip" -@)
  else
    tar --sort=name --owner=0 --group=0 --numeric-owner --mode='u+rwX,go=rX,go-w' --mtime="@${SOURCE_DATE_EPOCH}" \
      -C dist/stage -cf - "$name" | gzip -n -9 > "dist/${name}.tar.gz"
  fi
done
rm -rf dist/stage
(cd dist && sha256sum -- * > SHA256SUMS)
cat dist/SHA256SUMS
