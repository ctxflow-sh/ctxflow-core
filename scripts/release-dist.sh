#!/usr/bin/env bash
# Builds the assets of a GitHub Release into <outdir> (default: dist/release):
#   ctxflow_<version>_<os>_<arch>.tar.gz|zip  the server binary (web app embedded) + model-prices.json (the list prices)
#                                             + LICENSE + ee/LICENSE + THIRD_PARTY_NOTICES.txt
#   ctxflow-deploy_<version>.tar.gz           the self-hosting kit (deploy/ of the checked-out commit, tracked files only)
#   SHA256SUMS                                checksums of all of the above
# The binary is built the same way as in the Dockerfile (CGO off, -trimpath, version in main.version), once per platform,
# over one web build. Run it from a checkout of the tag, through `make -C go release VERSION=0.7.0` (which also writes the
# release notes). It needs Linux (GNU tar, coreutils), pnpm (with `pnpm install` done), Go, zip, gzip and git.
# The list prices are the file that RELEASE_PRICE_LIST names (an absolute path), already downloaded and checked: the
# release workflow gives the archives the same file as the image. Without it, the script downloads and checks the list
# from the ctxflow hub (CTXFLOW_HUB_URL changes it). It fails when it has neither.
set -euo pipefail

version="${1:?usage: release-dist.sh <version> [outdir]}"
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

for tool in pnpm go zip tar gzip git sha256sum; do
  command -v "$tool" > /dev/null || { echo "release-dist.sh: $tool is required and not on PATH" >&2; exit 1; }
done

# Only the default folder is emptied; any other one must be empty, so a typo never deletes someone's files.
out=$(mkdir -p "${2:-$root/dist/release}" && cd "${2:-$root/dist/release}" && pwd)
if [ "$out" = "$root/dist/release" ]; then
  rm -rf "${out:?}"/*
elif [ -n "$(ls -A "$out")" ]; then
  echo "release-dist.sh: $out is not empty" >&2
  exit 1
fi
platforms="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64"

cd "$root"

# Same timestamp in every archive, so the same commit and price list give the same files.
stamp=$(git log -1 --format=%cI)
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT

# First, so a list that cannot be had stops the release before the long builds.
if [ -n "${RELEASE_PRICE_LIST:-}" ]; then
  [ -s "$RELEASE_PRICE_LIST" ] || { echo "release-dist.sh: no price list at $RELEASE_PRICE_LIST" >&2; exit 1; }
  cp "$RELEASE_PRICE_LIST" "$stage/model-prices.json"
else
  (cd go && go run ./tools/pricelist -out "$stage/model-prices.json")
fi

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
  cp "$stage/model-prices.json" "$dir/model-prices.json"
  cp LICENSE "$dir/LICENSE"
  mkdir "$dir/ee" && cp ee/LICENSE "$dir/ee/LICENSE"
  # The notices list the Go modules linked into this very binary, so there is one file per platform.
  (cd go/tools/notices && go run . -binary "$dir/$bin" -maps "$stage/maps" -npm-root "$root" -licenses "$root/licenses" \
    -out "$dir/THIRD_PARTY_NOTICES.txt")
  if [ "$os" = windows ]; then
    find "$dir" -exec touch -d "$stamp" {} +
    (cd "$stage" && find "$name" -type f | sort | TZ=UTC zip -X -q "$out/$name.zip" -@)
  else
    tar -C "$stage" --sort=name --mtime="$stamp" --owner=0 --group=0 --numeric-owner -cf - "$name" | gzip -n > "$out/$name.tar.gz"
  fi
done

# The kit: only tracked files of deploy/, so .env, origin/ keys and local overrides never go in (deploy/.gitattributes leaves out
# docker-compose.build.yml, which needs a checkout). git archive extracts them and tar packs them like the binaries, with the commit
# time (`git archive --mtime` needs a newer git than some runners have). The folder has no version in its name: compose derives nothing
# from it now (`name:` is fixed), and extracting a new release over the old folder keeps .env and origin/.
mkdir "$stage/ctxflow-deploy"
git archive --format=tar HEAD:deploy | tar -x -C "$stage/ctxflow-deploy"
# The repo copy points at the `main` image; the kit points at the release minor (the image tag of the release is X.Y as well).
minor=${version%.*}
sed -i "s|ghcr.io/ctxflow-sh/ctxflow-core:main}|ghcr.io/ctxflow-sh/ctxflow-core:${minor}}|" "$stage/ctxflow-deploy/local/compose.yaml"
sed -i "s|the \`main\` tag of|the \`${minor}\` tag of|" "$stage/ctxflow-deploy/README.md"
grep -q "ghcr.io/ctxflow-sh/ctxflow-core:${minor}}" "$stage/ctxflow-deploy/local/compose.yaml" || { echo "release-dist.sh: the image tag of deploy/local/compose.yaml was not stamped" >&2; exit 1; }
tar -C "$stage" --sort=name --mtime="$stamp" --owner=0 --group=0 --numeric-owner -cf - ctxflow-deploy | gzip -n > "$out/ctxflow-deploy_${version}.tar.gz"

(cd "$out" && sha256sum -- * > SHA256SUMS)
ls -l "$out"
