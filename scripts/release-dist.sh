#!/usr/bin/env bash
# Builds the assets of a GitHub Release into <outdir> (default: dist/release):
#   ctxflow_<version>_<os>_<arch>.tar.gz|zip  the server binary (web app embedded) + LICENSE + ee/LICENSE + THIRD_PARTY_NOTICES.txt
#   ctxflow-deploy_<version>.tar.gz           the self-hosting kit (deploy/ of the checked-out commit, tracked files only)
#   SHA256SUMS                                checksums of all of the above
# The binary is built the same way as in the Dockerfile (CGO off, -trimpath, version in main.version), once per platform,
# over one web build. Run it from a checkout of the tag: `scripts/release-dist.sh 0.7.0`. It needs pnpm (with
# `pnpm install` done), Go, zip and tar. Release notes: scripts/release-notes.sh.
set -euo pipefail

version="${1:?usage: release-dist.sh <version> [outdir]}"
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
out=$(mkdir -p "${2:-$root/dist/release}" && cd "${2:-$root/dist/release}" && pwd)
platforms="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64"

cd "$root"
rm -rf "$out"/*

# Same timestamp in every archive, so the same commit gives the same files.
stamp=$(git log -1 --format=%cI)
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT

# One web build for all platforms, as in the Dockerfile: hidden source maps list the npm packages (go/tools/notices),
# so they are moved out of the web app before it is embedded.
rm -rf dist/app
pnpm exec vite build --sourcemap hidden
mkdir "$stage/maps"
find dist/app -name '*.map' -exec mv -t "$stage/maps" {} +
make -C go spa

for platform in $platforms; do
  os=${platform%/*}
  arch=${platform#*/}
  name="ctxflow_${version}_${os}_${arch}"
  bin=ctxflow
  [ "$os" = windows ] && bin=ctxflow.exe
  dir="$stage/$name"
  mkdir -p "$dir"
  (cd go && CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -ldflags "-s -w -X main.version=${version}" -o "$dir/$bin" ./cmd/ctxflow)
  cp LICENSE "$dir/LICENSE"
  mkdir "$dir/ee" && cp ee/LICENSE "$dir/ee/LICENSE"
  # The notices list the Go modules linked into this very binary, so there is one file per platform.
  (cd go/tools/notices && go run . -binary "$dir/$bin" -maps "$stage/maps" -npm-root "$root" -licenses "$root/licenses" \
    -out "$dir/THIRD_PARTY_NOTICES.txt")
  if [ "$os" = windows ]; then
    find "$dir" -exec touch -d "$stamp" {} +
    (cd "$dir" && find . -type f | sort | sed 's|^\./||' | TZ=UTC zip -X -q "$out/$name.zip" -@)
  else
    tar -C "$dir" --sort=name --mtime="$stamp" --owner=0 --group=0 --numeric-owner -cf - . | gzip -n > "$out/$name.tar.gz"
  fi
done

# The kit: only tracked files of deploy/ (--mtime, because a tree has no commit time), so .env, origin/ keys and local overrides never go in.
git archive --format=tar --mtime="$stamp" --prefix="ctxflow-deploy-${version}/" HEAD:deploy | gzip -n > "$out/ctxflow-deploy_${version}.tar.gz"

(cd "$out" && sha256sum -- * > SHA256SUMS)
ls -l "$out"
